package cli

import (
	"context"
	"fmt"
	"github.com/creght-dev/creght-cli/internal/creght"
	"path/filepath"
	"strings"
)

// splitFlagArgs separates positional arguments from flag arguments. Flags are
// expected in `--name=value` form (the convention used across the CLI), so any
// token starting with "-" is treated as a flag and everything else as a
// positional. This lets single-file commands accept the path in any position
// (e.g. `creght cat page/Index.tsx --site_id=a/b`).
func splitFlagArgs(args []string) (positionals []string, flagArgs []string) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
		} else {
			positionals = append(positionals, a)
		}
	}
	return positionals, flagArgs
}

// resolveRemotePath normalizes a user-supplied path into a canonical remote site
// path (e.g. "/page/Index.tsx"). Local workspace paths mirror remote paths, so
// it accepts either a remote path ("/page/x.tsx") or a workspace-relative path
// ("page/x.tsx").
func resolveRemotePath(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", fmt.Errorf("empty path")
	}
	clean := filepath.ToSlash(filepath.Clean(strings.TrimPrefix(input, "/")))
	if clean == "." || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("unsafe path: %s", input)
	}
	return "/" + clean, nil
}

// resolveWorkspacePath converts a user-supplied <path> into a canonical remote
// site path. A path starting with "/" is always workspace-root relative. A
// relative path resolves against the current working directory when that lies
// inside the workspace root — so `creght push Index.tsx` from page/ means
// /page/Index.tsx, like git — and falls back to workspace-root relative
// otherwise (e.g. when operating on another workspace via --dir).
func resolveWorkspacePath(root, input string) (string, error) {
	return (&invocation{}).resolveWorkspacePath(root, input)
}

func (r *invocation) resolveWorkspacePath(root string, input string) (string, error) {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "/") {
		return resolveRemotePath(input)
	}
	absRoot, err := r.store.Abs(root)
	if err != nil {
		return resolveRemotePath(input)
	}
	if resolved, err := r.evalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}
	cwd, err := r.getwd()
	if err != nil {
		return resolveRemotePath(input)
	}
	if resolved, err := r.evalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	if !isPathInside(absRoot, cwd) {
		return resolveRemotePath(input)
	}
	rel, err := filepath.Rel(absRoot, filepath.Join(cwd, filepath.FromSlash(input)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return resolveRemotePath(input)
	}
	return resolveRemotePath(filepath.ToSlash(rel))
}

func findRemoteFile(files []creght.File, remotePath string) (creght.File, bool) {
	for _, f := range files {
		if !f.IsDir && f.Path == remotePath {
			return f, true
		}
	}
	return creght.File{}, false
}

// runCat prints a single site file's content to stdout, from the remote site
// (default) or the local workspace. Reading one remote file no longer requires
// pulling the whole workspace. Inside a pulled workspace it discovers
// .creght/state.json like pull/push, so --site_id is optional there.
func runCat(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	positionals, flagArgs := splitFlagArgs(args)
	fs := r.flags("cat")
	siteID := fs.String("site_id", "", "project_id/site_id")
	dir := fs.String("dir", ".", "local directory")
	ref := fs.String("ref", "remote", "which version to read: remote | local")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) != 1 {
		return fmt.Errorf("cat requires exactly one <path> argument, e.g. creght cat page/Index.tsx")
	}

	resolvedDir, resolvedSiteID, err := r.resolveSiteWorkspace(*dir, *siteID, !flagWasSet(fs, "dir"), false)
	if err != nil {
		return err
	}
	*dir, *siteID = resolvedDir, resolvedSiteID

	remotePath, err := r.resolveWorkspacePath(*dir, positionals[0])
	if err != nil {
		return err
	}

	switch *ref {
	case "local":
		entry, ok, err := r.store.LocalFileEntry(*dir, remotePath, false)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("local file not found: %s", remotePath)
		}
		fmt.Fprint(r.out, entry.Body)
		return nil
	case "remote":
		projectID, realSiteID, err := parseSiteRef(*siteID)
		if err != nil {
			return err
		}
		client, _, err := r.clientFromConfig()
		if err != nil {
			return err
		}
		files, err := client.GetFileList(ctx, projectID, realSiteID)
		if err != nil {
			return err
		}
		file, ok := findRemoteFile(files.List, remotePath)
		if !ok {
			return fmt.Errorf("remote file not found: %s", remotePath)
		}
		fmt.Fprint(r.out, file.Body)
		return nil
	default:
		return fmt.Errorf("--ref must be remote or local, got %q", *ref)
	}
}

// diffOneFile prints a line diff (remote vs local) for a single file.
func diffOneFile(ctx context.Context, projectID string, realSiteID string, dir string, rawPath string) error {
	r := invocationFor(ctx)
	remotePath, err := r.resolveWorkspacePath(dir, rawPath)
	if err != nil {
		return err
	}
	ignore, err := r.store.LoadCreghtIgnore(dir)
	if err != nil {
		return err
	}
	if ignore.Matches(remotePath) {
		fmt.Fprintf(r.out, "ignored %s by %s\n", remotePath, creghtIgnoreFileName)
		return nil
	}

	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	files, err := client.GetFileList(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	remoteBody := ""
	if file, ok := findRemoteFile(files.List, remotePath); ok {
		remoteBody = file.Body
	}

	local, _, err := r.store.LocalFileEntry(dir, remotePath, false)
	if err != nil {
		return err
	}
	localBody := local.Body

	if remoteBody == localBody {
		fmt.Fprintf(r.out, "no changes: %s\n", remotePath)
		return nil
	}
	fmt.Fprint(r.out, unifiedLineDiff("remote:"+remotePath, "local:"+remotePath, remoteBody, localBody))
	return nil
}

// pullOneFile downloads a single remote file into the workspace and updates
// just that file's base state. When the file changed both locally and remotely
// it three-way merges against the recorded base; overlapping edits write
// conflict markers. --force overwrites local with the remote copy.
func pullOneFile(ctx context.Context, projectID string, realSiteID string, dir string, rawPath string, force bool) error {
	r := invocationFor(ctx)
	remotePath, err := r.resolveWorkspacePath(dir, rawPath)
	if err != nil {
		return err
	}
	ignore, err := r.store.LoadCreghtIgnore(dir)
	if err != nil {
		return err
	}
	if ignore.Matches(remotePath) {
		fmt.Fprintf(r.out, "ignored %s by %s\n", remotePath, creghtIgnoreFileName)
		return nil
	}

	client, cfg, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	files, err := client.GetFileList(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	remoteSnap := filterIgnoredSnapshot(ignore, remoteFileSnapshot(files.List))
	remoteEntry, ok := remoteSnap[remotePath]
	if !ok {
		return fmt.Errorf("remote file not found: %s", remotePath)
	}

	state, hasState, err := r.store.LoadWorkspaceState(dir)
	if err != nil {
		return err
	}
	local, localOK, err := r.store.LocalFileEntry(dir, remotePath, true)
	if err != nil {
		return err
	}
	base, baseOK := state.Files[remotePath]

	writeEntry := remoteEntry
	conflicted := false
	if !force && localOK && local.Hash != remoteEntry.Hash {
		if !hasState || !baseOK {
			return fmt.Errorf("%s exists locally with no base state; move it aside or use --force to overwrite it", remotePath)
		}
		if local.Hash != base.Hash {
			// Changed both locally and remotely: merge against the base.
			local, err = r.store.LoadLocalBody(local)
			if err != nil {
				return err
			}
			if hasConflictMarkers(local.Body) {
				return singleFileMarkerError(remotePath)
			}
			baseText, ok := r.store.ReadBaseObject(dir, base.Hash)
			if !ok {
				return fmt.Errorf("%s changed both locally and remotely and no base content is recorded; use --force to overwrite the local file", remotePath)
			}
			merged, clean := merge3(baseText, local.Body, remoteEntry.Body)
			writeEntry.Body = merged
			conflicted = !clean
		}
	}

	if localOK {
		backupDir, err := r.store.BackupOverwrittenLocalFiles(dir, state, hasState,
			map[string]snapshotEntry{remotePath: local}, map[string]string{remotePath: writeEntry.Body})
		if err != nil {
			return err
		}
		if backupDir != "" {
			fmt.Fprintf(r.out, "Backed up local file to %s\n", backupDir)
		}
	}

	if err := r.store.WritePulledFile(dir, writeEntry); err != nil {
		return err
	}
	if err := r.store.PutStateFileEntry(dir, projectID+"/"+realSiteID, cfg.APIHost, remoteEntry); err != nil {
		return err
	}
	if conflicted {
		fmt.Fprintf(r.out, "conflict %s: wrote conflict markers\n", remotePath)
		return fmt.Errorf("pulled with conflicts; edit the conflict markers or run creght resolve, then push")
	}
	if writeEntry.Body != remoteEntry.Body {
		fmt.Fprintf(r.out, "merged %s\n", remotePath)
	}
	fmt.Fprintf(r.out, "Pulled %s\n", remotePath)
	return nil
}

// pushOneFile uploads a single local file. Without --force it refuses when the
// remote copy moved since the last pull (pull merges it first); with --force it
// overwrites remote after backing up the diverged remote copy.
func pushOneFile(ctx context.Context, projectID string, realSiteID string, dir string, rawPath string, force bool) error {
	r := invocationFor(ctx)
	remotePath, err := r.resolveWorkspacePath(dir, rawPath)
	if err != nil {
		return err
	}
	ignore, err := r.store.LoadCreghtIgnore(dir)
	if err != nil {
		return err
	}
	if ignore.Matches(remotePath) {
		fmt.Fprintf(r.out, "ignored %s by %s\n", remotePath, creghtIgnoreFileName)
		return nil
	}

	siteRef := projectID + "/" + realSiteID
	state, hasState, err := r.store.LoadWorkspaceState(dir)
	if err != nil {
		return err
	}
	if !hasState {
		return fmt.Errorf("%s is not a creght workspace (missing .creght/state.json); run creght pull first", dir)
	}
	if strings.TrimSpace(state.SiteID) != "" && state.SiteID != siteRef {
		return fmt.Errorf("workspace state belongs to %s, not %s", state.SiteID, siteRef)
	}

	local, ok, err := r.store.LocalFileEntry(dir, remotePath, true)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("local file not found: %s (to delete remote files, use creght push --delete)", remotePath)
	}
	if !force && hasConflictMarkers(local.Body) {
		return singleFileMarkerError(remotePath)
	}

	client, cfg, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	files, err := client.GetFileList(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	remoteEntry, remoteOK := remoteFileSnapshot(files.List)[remotePath]
	if remoteOK && remoteEntry.Readonly {
		return fmt.Errorf("%s is readonly", remotePath)
	}
	if remoteOK && remoteEntry.Hash == local.Hash {
		// A matching hash means the remote text can also be used to check for
		// markers when the local body was deferred.
		if !force && hasConflictMarkers(remoteEntry.Body) {
			return singleFileMarkerError(remotePath)
		}
		if err := r.store.PutStateFileEntry(dir, siteRef, cfg.APIHost, remoteEntry); err != nil {
			return err
		}
		fmt.Fprintf(r.out, "%s is already up to date\n", remotePath)
		return nil
	}

	base, baseOK := state.Files[remotePath]
	if !force && remoteOK {
		switch {
		case !baseOK:
			return fmt.Errorf("no base state for %s; run creght pull %s first, or use --force to overwrite the remote file", remotePath, rawPath)
		case remoteEntry.Hash != base.Hash && local.Hash == base.Hash:
			return fmt.Errorf("%s changed remotely and has no local edits; run creght pull %s instead, or use --force to overwrite it", remotePath, rawPath)
		case remoteEntry.Hash != base.Hash:
			return fmt.Errorf("%s changed both locally and remotely; run creght pull %s to merge, or use --force to overwrite the remote file", remotePath, rawPath)
		}
	}
	local, err = r.store.LoadLocalBody(local)
	if err != nil {
		return err
	}
	if !force && hasConflictMarkers(local.Body) {
		return singleFileMarkerError(remotePath)
	}

	if force && remoteOK && (!baseOK || remoteEntry.Hash != base.Hash) {
		backupDir, err := r.store.WriteBackupFiles(dir, "remote", map[string]string{remotePath: remoteEntry.Body})
		if err != nil {
			return err
		}
		fmt.Fprintf(r.out, "Backed up remote file to %s\n", backupDir)
	}

	action := createFileAction(remotePath, local.Body)
	if remoteOK {
		action = updateFileAction(remoteEntry, local.Body)
	}
	if _, err := client.DoSiteAction(ctx, projectID, realSiteID, newClientID(), []creght.SiteActionChange{action.Action}); err != nil {
		return err
	}
	if err := r.store.PutStateFileEntry(dir, siteRef, cfg.APIHost, snapshotEntry{Path: remotePath, Hash: local.Hash, Body: local.Body}); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Pushed %s\n", remotePath)
	return nil
}

func singleFileMarkerError(path string) error {
	return fmt.Errorf("%s contains unresolved conflict markers; edit the file or run creght resolve", path)
}

// runRemove deletes one remote file, whether or not .creghtignore hides it.
//
// This is the escape hatch the ignore rules otherwise close off: push --delete
// plans deletions from the base state, and an ignored path has no base entry,
// so the remote copy of an ignored file was previously unreachable from the
// CLI. It is also path-scoped, which push --delete is not — that flag deletes
// every remote file missing locally, all or nothing.
//
// The local copy is left alone: this deletes on the site, not on disk. If a
// local copy is still there and not ignored, the next push re-creates the
// remote file, so say so instead of letting it come back unexplained.
func runRemove(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	positionals, flagArgs := splitFlagArgs(args)
	fs := r.flags("rm")
	siteID := fs.String("site_id", "", "project_id/site_id")
	dir := fs.String("dir", ".", "local directory")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) != 1 {
		return fmt.Errorf("rm requires exactly one <path> argument, e.g. creght rm docs/notes.md")
	}

	resolvedDir, resolvedSiteID, err := r.resolveSiteWorkspace(*dir, *siteID, !flagWasSet(fs, "dir"), false)
	if err != nil {
		return err
	}
	*dir, *siteID = resolvedDir, resolvedSiteID
	if err := r.store.RefuseSnapshotWorkspace(*dir, "rm"); err != nil {
		return err
	}

	remotePath, err := r.resolveWorkspacePath(*dir, positionals[0])
	if err != nil {
		return err
	}

	projectID, realSiteID, err := parseSiteRef(*siteID)
	if err != nil {
		return err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return err
	}
	files, err := client.GetFileList(ctx, projectID, realSiteID)
	if err != nil {
		return err
	}
	if _, ok := findRemoteFile(files.List, remotePath); !ok {
		return fmt.Errorf("remote file not found: %s", remotePath)
	}

	changes := []creght.SiteActionChange{deleteFileAction(remotePath).Action}
	if _, err := client.DoSiteAction(ctx, projectID, realSiteID, newClientID(), changes); err != nil {
		return err
	}
	if err := r.store.DropStateFileEntry(*dir, remotePath); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "deleted remote %s\n", remotePath)

	localPath, err := r.store.RemotePathToLocal(*dir, remotePath)
	if err == nil {
		if _, statErr := r.store.Stat(localPath); statErr == nil {
			ignore, ignoreErr := r.store.LoadCreghtIgnore(*dir)
			if ignoreErr == nil && !ignore.Matches(remotePath) {
				fmt.Fprintf(r.out, "local copy kept at %s; creght push will re-create the remote file until you delete it locally too\n", localPath)
			} else {
				fmt.Fprintf(r.out, "local copy kept at %s (ignored by .creghtignore, so push leaves it alone)\n", localPath)
			}
		}
	}
	fmt.Fprintf(r.out, "rm does not publish. Use creght publish to promote the change to the live site.\n")
	return nil
}
