package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/creght-dev/creght-cli/internal/creght"
	"github.com/creght-dev/creght-cli/internal/workspace"
)

const tableFileDir = "/platform/table/"

// tableKeyFromPath returns the key of the JSON table a site path defines, or
// "" when the path is not a table definition.
func tableKeyFromPath(remotePath string) string {
	name, ok := strings.CutPrefix(remotePath, tableFileDir)
	if !ok || strings.Contains(name, "/") {
		return ""
	}
	key, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return ""
	}
	return key
}

// applyTableFiles makes the project's JSON tables match platform/table/*.json.
// A push stores those files like any other site file, which by itself leaves
// Func's ctx.db without the table.
//
// A missing table is always created. An existing one is changed only when its
// file is in changes: tables belong to the project and are also edited in the
// web editor, so a file nobody touched must not undo such an edit. Tables are
// never deleted, because that would delete their records.
//
// known lists the site paths to consider besides the changed ones; what is not
// on disk, or is in skipped, is left out. A workspace without table files costs
// no file access and no request.
func (r *invocation) applyTableFiles(ctx context.Context, client *creght.Client, projectID, dir string, known iter.Seq[string], changes []workspace.FileChange, skipped []string) error {
	candidates := map[string]bool{}
	for p := range known {
		if tableKeyFromPath(p) != "" {
			candidates[p] = true
		}
	}
	changed := map[string]bool{}
	for _, c := range changes {
		key := tableKeyFromPath(c.Path)
		if key == "" {
			continue
		}
		if c.Action == "file_delete" {
			delete(candidates, c.Path)
			fmt.Fprintf(r.out, "table %s: file deleted, table kept with its records (creght table delete --key=%s removes it)\n", key, key)
			continue
		}
		changed[c.Path] = true
		candidates[c.Path] = true
	}
	for _, p := range skipped {
		delete(candidates, p)
	}
	if len(candidates) == 0 {
		return nil
	}

	ignore, err := r.store.LoadCreghtIgnore(dir)
	if err != nil {
		return err
	}
	var paths []string
	bodies := map[string][]byte{}
	for _, p := range slices.Sorted(maps.Keys(candidates)) {
		if ignore.Matches(p) {
			continue
		}
		local, err := r.store.RemotePathToLocal(dir, p)
		if err != nil {
			return err
		}
		body, err := r.store.ReadFile(local)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted locally, and --delete was not given
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		paths = append(paths, p)
		bodies[p] = body
	}
	if len(paths) == 0 {
		return nil
	}

	list, err := client.GetProjectTableList(ctx, projectID, url.Values{"limit": {"-1"}})
	if err != nil {
		return fmt.Errorf("files were pushed, but their tables were not checked: %w", err)
	}
	existing := map[string]creght.ProjectTable{}
	for _, table := range list.List {
		existing[table.Key] = table
	}

	var errs []error
	for _, p := range paths {
		remote, exists := existing[tableKeyFromPath(p)]
		if err := applyTableFile(ctx, r.out, client, projectID, p, bodies[p], remote, exists, changed[p]); err != nil {
			errs = append(errs, fmt.Errorf("%s was pushed, but its table was not saved: %w", strings.TrimPrefix(p, "/"), err))
		}
	}
	return errors.Join(errs...)
}

func applyTableFile(ctx context.Context, out io.Writer, client *creght.Client, projectID, filePath string, body []byte, remote creght.ProjectTable, exists, mayUpdate bool) error {
	table, err := parseTableFile(body)
	if err != nil {
		if exists && !mayUpdate {
			return nil
		}
		return err
	}
	key := tableKeyFromPath(filePath)
	if !exists {
		table.Key = key
		if _, err := client.CreateProjectTable(ctx, projectID, table); err != nil {
			return err
		}
		fmt.Fprintf(out, "created table %s\n", key)
		return nil
	}
	if sameTableDefinition(table, remote) {
		return nil
	}
	if !mayUpdate {
		file := strings.TrimPrefix(filePath, "/")
		fmt.Fprintf(out, "table %s differs from %s, which this push did not change; left as is (creght push %s applies the file)\n", key, file, file)
		return nil
	}
	if err := client.UpdateProjectTable(ctx, projectID, remote.ID, table); err != nil {
		return err
	}
	fmt.Fprintf(out, "updated table %s\n", key)
	return nil
}

// parseTableFile reads a table definition under the rules the web editor's
// agent applies to the same file, so a mistake is named here instead of
// surfacing later in a Func.
func parseTableFile(body []byte) (creght.ProjectTable, error) {
	var file struct {
		Name       string          `json:"name"`
		Desc       string          `json:"desc"`
		JSONSchema json.RawMessage `json:"json_schema"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return creght.ProjectTable{}, fmt.Errorf("%w (allowed fields: name, desc, json_schema; the file name is the key)", err)
	}
	if strings.TrimSpace(file.Name) == "" {
		return creght.ProjectTable{}, fmt.Errorf(`"name" is required`)
	}
	var schema struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if len(file.JSONSchema) == 0 {
		return creght.ProjectTable{}, fmt.Errorf(`"json_schema" is required`)
	}
	if err := json.Unmarshal(file.JSONSchema, &schema); err != nil {
		return creght.ProjectTable{}, fmt.Errorf(`"json_schema": %w`, err)
	}
	if schema.Type != "object" || len(schema.Properties) == 0 {
		return creght.ProjectTable{}, fmt.Errorf(`"json_schema" must have "type": "object" and at least one entry in "properties"`)
	}
	for _, name := range schema.Required {
		if _, ok := schema.Properties[name]; !ok {
			return creght.ProjectTable{}, fmt.Errorf(`"json_schema".required names %q, which is not in "properties"`, name)
		}
	}
	return creght.ProjectTable{Name: file.Name, Desc: file.Desc, JsonSchema: file.JSONSchema}, nil
}

// sameTableDefinition ignores a description the file leaves out: the update
// request cannot clear one.
func sameTableDefinition(file, remote creght.ProjectTable) bool {
	var a, b any
	if json.Unmarshal(file.JsonSchema, &a) != nil || json.Unmarshal(remote.JsonSchema, &b) != nil {
		return false
	}
	return file.Name == remote.Name && (file.Desc == "" || file.Desc == remote.Desc) && reflect.DeepEqual(a, b)
}
