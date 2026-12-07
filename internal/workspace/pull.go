package workspace

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/creght-dev/creght-cli/internal/creght"
)

// PullOptions are pull's flags.
type PullOptions struct {
	// Force overwrites local files with the remote workspace instead of
	// merging; overwritten local work is backed up under .creght/backup/.
	Force bool
	// SkipAgentsFile leaves out the AGENTS.md a pull otherwise writes into a
	// workspace that has none.
	SkipAgentsFile bool
}

// PullResult reports what a pull did.
type PullResult struct {
	Dir     string
	Changed int
	// Merged are files changed on both sides whose edits merged cleanly.
	Merged []string
	// Conflicted are files changed on both sides with overlapping edits; they
	// now hold conflict markers to edit or resolve before pushing.
	Conflicted []string
	// BackupDir is where overwritten local work was saved, if any.
	BackupDir         string
	AgentsFileCreated bool
}

// Pull merges the site's remote workspace into dir (a new directory, or a
// workspace of the same site), three-way against the recorded base, and records
// the new base. apiHost is stamped on a workspace that has none recorded.
func (store Storage) Pull(ctx context.Context, client *creght.Client, projectID string, siteID string, dir string, apiHost string, opts PullOptions, out io.Writer) (PullResult, error) {
	store = store.WithContext(ctx).WithWorkspaceCache()
	if out == nil {
		out = io.Discard
	}
	siteRef := projectID + "/" + siteID
	if err := store.RefuseSnapshotWorkspace(dir, "pull without --version_no"); err != nil {
		return PullResult{}, err
	}
	state, hasState, err := store.LoadWorkspaceState(dir)
	if err != nil {
		return PullResult{}, err
	}
	if hasState && strings.TrimSpace(state.SiteID) != "" && state.SiteID != siteRef {
		return PullResult{}, fmt.Errorf("workspace state belongs to %s, not %s", state.SiteID, siteRef)
	}

	files, err := client.GetFileList(ctx, projectID, siteID)
	if err != nil {
		return PullResult{}, err
	}

	remoteSnap, err := store.RemoteFileSnapshotForWorkspace(dir, files.List)
	if err != nil {
		return PullResult{}, err
	}
	var outcome PullOutcome
	if opts.Force {
		ignore, err := store.LoadCreghtIgnore(dir)
		if err != nil {
			return PullResult{}, err
		}
		state.Files = FilterIgnoredState(ignore, state.Files)
		localFiles, err := store.localFileIndex(dir)
		if err != nil {
			return PullResult{}, err
		}
		incoming := map[string]string{}
		for path, entry := range remoteSnap {
			incoming[path] = entry.Body
		}
		outcome.backupDir, err = store.BackupOverwrittenLocalFiles(dir, state, hasState, localFiles, incoming)
		if err != nil {
			return PullResult{}, err
		}
		if err := store.WriteRemoteFilesToWorkspace(dir, files.List); err != nil {
			return PullResult{}, err
		}
		if err := store.SaveWorkspaceState(dir, siteRef, apiHost, remoteSnap); err != nil {
			return PullResult{}, err
		}
		outcome.changed = len(remoteSnap)
	} else {
		outcome, err = store.SafePullWorkspace(dir, siteRef, apiHost, remoteSnap, out)
		if err != nil {
			return PullResult{}, err
		}
	}

	result := PullResult{
		Dir:        dir,
		Changed:    outcome.changed,
		Merged:     outcome.merged,
		Conflicted: outcome.conflicted,
		BackupDir:  outcome.backupDir,
	}
	if !opts.SkipAgentsFile {
		result.AgentsFileCreated, err = store.EnsurePulledAgentsFile(dir, nil)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// pullOutcome summarizes what a pull did, for reporting.
type PullOutcome struct {
	changed    int
	merged     []string // both sides changed, auto-merged cleanly
	conflicted []string // both sides changed, conflict markers written
	backupDir  string   // where overwritten local work was saved, if any
}

func (store Storage) SafePullWorkspace(root string, siteID string, apiHost string, remoteFiles map[string]SnapshotEntry, out io.Writer) (PullOutcome, error) {
	var outcome PullOutcome
	ignore, err := store.LoadCreghtIgnore(root)
	if err != nil {
		return outcome, err
	}
	remoteFiles = FilterIgnoredSnapshot(ignore, remoteFiles)
	state, hasState, err := store.LoadWorkspaceState(root)
	if err != nil {
		return outcome, err
	}
	state.Files = FilterIgnoredState(ignore, state.Files)
	if hasState && strings.TrimSpace(state.SiteID) != "" && state.SiteID != siteID {
		return outcome, fmt.Errorf("workspace state belongs to %s, not %s", state.SiteID, siteID)
	}

	localFiles, err := store.localFileIndex(root)
	if err != nil {
		return outcome, err
	}

	// A clean pull only needs the hashes. A file edited on both sides needs
	// the local body for marker detection, merge, and any resulting backup.
	err = store.loadLocalBodies(localFiles, func(local SnapshotEntry) bool {
		base, baseOK := state.Files[local.Path]
		remote, remoteOK := remoteFiles[local.Path]
		return hasState && baseOK && remoteOK && local.Hash != base.Hash &&
			remote.Hash != base.Hash && local.Hash != remote.Hash
	})
	if err != nil {
		return outcome, err
	}

	filePlan := BuildPullEntryPlan("file", state.Files, hasState, localFiles, remoteFiles, func(hash string) (string, bool) {
		return store.ReadBaseObject(root, hash)
	})
	if len(filePlan.Conflicts) > 0 {
		for _, conflict := range filePlan.Conflicts {
			fmt.Fprintf(out, "conflict %s %s: %s\n", conflict.Kind, conflict.Path, conflict.Reason)
		}
		return outcome, fmt.Errorf("pull has conflicts; resolve local changes first, or use --force to overwrite local files")
	}

	incoming := map[string]string{}
	for _, entry := range filePlan.CleanMerges {
		incoming[entry.Path] = entry.Body
	}
	for _, entry := range filePlan.ConflictWrites {
		incoming[entry.Path] = entry.Body
	}
	outcome.backupDir, err = store.BackupOverwrittenLocalFiles(root, state, hasState, localFiles, incoming)
	if err != nil {
		return outcome, err
	}

	// Keep the phases in order. A failed worktree write must prevent every
	// subsequent phase, including updating state and writing base objects.
	for _, entries := range [][]SnapshotEntry{filePlan.Writes, filePlan.CleanMerges, filePlan.ConflictWrites} {
		if err := forFiles(store, entries, func(store Storage, _ int, entry SnapshotEntry) error {
			return store.WritePulledFile(root, entry)
		}); err != nil {
			return outcome, err
		}
	}
	for _, entry := range filePlan.CleanMerges {
		outcome.merged = append(outcome.merged, entry.Path)
	}
	for _, entry := range filePlan.ConflictWrites {
		outcome.conflicted = append(outcome.conflicted, entry.Path)
	}
	if err := forFiles(store, filePlan.Deletes, func(store Storage, _ int, path string) error {
		return store.deletePulledFile(root, path)
	}); err != nil {
		return outcome, err
	}
	if err := store.SaveWorkspaceState(root, siteID, apiHost, remoteFiles); err != nil {
		return outcome, err
	}
	outcome.changed = len(filePlan.Writes) + len(filePlan.CleanMerges) + len(filePlan.ConflictWrites) + len(filePlan.Deletes)
	return outcome, nil
}

func (store Storage) WritePulledFile(root string, entry SnapshotEntry) error {
	localPath, err := store.RemotePathToLocal(root, entry.Path)
	if err != nil {
		return err
	}
	if err := store.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return fmt.Errorf("create parent dir for %s: %w", entry.Path, err)
	}
	if err := store.WriteFile(localPath, []byte(entry.Body), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", entry.Path, err)
	}
	return nil
}

func (store Storage) deletePulledFile(root string, remotePath string) error {
	localPath, err := store.RemotePathToLocal(root, remotePath)
	if err != nil {
		return err
	}
	if err := store.Remove(localPath); err != nil && !isNotExist(err) {
		return fmt.Errorf("delete %s: %w", remotePath, err)
	}
	return nil
}
