package workspace

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/creght-dev/creght-cli/internal/creght"
)

func RemotePathToLocal(root string, remotePath string) (string, error) {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" || remotePath == "/" {
		return "", fmt.Errorf("invalid remote path: %q", remotePath)
	}

	clean := filepath.Clean(strings.TrimPrefix(remotePath, "/"))
	if clean == "." || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("unsafe remote path: %s", remotePath)
	}

	return filepath.Join(root, clean), nil
}

func (store Storage) RemotePathToLocal(root, remotePath string) (string, error) {
	if store.FS == nil {
		return RemotePathToLocal(root, remotePath)
	}
	rel, err := LocalPath(strings.TrimPrefix(strings.TrimSpace(remotePath), "/"))
	if err != nil || rel == "." {
		return "", fmt.Errorf("unsafe remote path: %q", remotePath)
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if strings.EqualFold(first, StateDirName) || strings.EqualFold(first, ".git") {
		return "", fmt.Errorf("remote path uses a reserved workspace directory: %q", remotePath)
	}
	return filepath.Join(root, rel), nil
}

func LocalPathToRemote(root string, localPath string) (string, error) {
	rel, err := filepath.Rel(root, localPath)
	if err != nil {
		return "", fmt.Errorf("relative path: %w", err)
	}
	if rel == "." || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("path is outside sync dir: %s", localPath)
	}

	return "/" + filepath.ToSlash(rel), nil
}

func IsPathInside(root string, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}

// walkWorkspaceFiles walks every syncable local file under root, calling fn
// with the local path. Local paths mirror remote site paths exactly
// (page/Index.tsx <-> /page/Index.tsx, backend/func/booking.ts <->
// /backend/func/booking.ts).
func (store Storage) WalkWorkspaceFiles(root string, fn func(localPath string) error) error {
	return store.walkWorkspaceFiles(root, "", fn)
}

func (store Storage) walkWorkspaceFiles(root, onlyPath string, fn func(localPath string) error) error {
	children, err := store.ReadDir(root)
	if isNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	ignore, err := store.LoadCreghtIgnore(root)
	if err != nil {
		return err
	}
	if err := store.rejectLegacyFrontendLayout(root, children, ignore); err != nil {
		return err
	}

	var target string
	if onlyPath != "" {
		target, err = store.RemotePathToLocal(root, onlyPath)
		if err != nil {
			return err
		}
	}
	err = store.walkChildren(root, children, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if ShouldSkipLocalPath(root, path) || (target != "" && !IsPathInside(path, target)) {
				return filepath.SkipDir
			}
			return nil
		}
		if ShouldSkipLocalPath(root, path) || (target != "" && path != target) {
			return nil
		}
		remotePath, err := LocalPathToRemote(root, path)
		if err != nil {
			return err
		}
		if ignore.Matches(remotePath) {
			return nil
		}
		return fn(path)
	})
	if err == fs.SkipAll || err == fs.SkipDir {
		return nil
	}
	return err
}

// rejectLegacyFrontendLayout errors on workspaces pulled by older CLI versions
// that nested site files under frontend/; syncing those paths as-is would
// create bogus remote /frontend/* files and delete the real remote files.
func (store Storage) rejectLegacyFrontendLayout(root string, children []fs.DirEntry, ignore *creghtIgnore) error {
	if ignore.Matches("/frontend") || ignore.Matches("/frontend/__creght_ignore_probe__") {
		return nil
	}
	for _, entry := range children {
		if entry.Name() == "frontend" && (entry.IsDir() || entry.Type()&fs.ModeSymlink != 0) {
			return store.checkLegacyFrontend(root, ignore)
		}
	}
	return nil
}

func (store Storage) checkLegacyFrontend(root string, ignore *creghtIgnore) error {
	frontendRoot := filepath.Join(root, "frontend")
	info, err := store.Stat(frontendRoot)
	if err != nil || !info.IsDir() {
		return nil
	}
	hasSyncableFile := false
	hasFile := false
	err = store.walkDir(frontendRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ShouldSkipLocalPath(root, path) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		hasFile = true
		remotePath, err := LocalPathToRemote(root, path)
		if err != nil {
			return err
		}
		if !ignore.Matches(remotePath) {
			hasSyncableFile = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return err
	}
	if hasSyncableFile || !hasFile {
		return fmt.Errorf("workspace %s uses the legacy frontend/ layout; local paths now mirror remote site paths exactly. Move files out of frontend/ to the workspace root (frontend/page/Index.tsx -> page/Index.tsx) or re-pull into a fresh directory", root)
	}
	return nil
}

func (store Storage) workspaceFilePaths(root string) ([]string, error) {
	var paths []string
	err := store.WalkWorkspaceFiles(root, func(path string) error {
		paths = append(paths, path)
		return nil
	})
	return paths, err
}

func (store Storage) WriteRemoteFilesToWorkspace(root string, files []creght.File) error {
	if err := store.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	ignore, err := store.LoadCreghtIgnore(root)
	if err != nil {
		return err
	}

	// The listing can contain multiple entries for a path. Use the last
	// entry, as a sequential overwrite would.
	byPath := map[string]SnapshotEntry{}
	for _, file := range files {
		if !file.IsDir && !ignore.Matches(file.Path) {
			byPath[file.Path] = SnapshotEntry{Path: file.Path, Body: file.Body}
		}
	}
	return forFiles(store, slices.Sorted(maps.Keys(byPath)), func(store Storage, _ int, path string) error {
		return store.WritePulledFile(root, byPath[path])
	})
}

// ensurePulledAgentsFile 给本地 agent 生成一份 AGENTS.md，已有（本地或远端）就不动。
// 这份文件会被 push 进站点，站点又会被复制成模板或别的项目，所以内容里不能写这个站点
// 特有的信息（project / site ID、编辑器地址）——复制过去就指错了站，而远端已有文件时
// 不会再生成新的去纠正它。站点身份由 .creght/state.json 记录。
func (store Storage) EnsurePulledAgentsFile(root string, files []creght.File) (bool, error) {
	ignore, err := store.LoadCreghtIgnore(root)
	if err != nil {
		return false, err
	}
	if ignore.Matches("/AGENTS.md") {
		return false, nil
	}
	for _, file := range files {
		if file.IsDir {
			continue
		}
		if strings.TrimSpace(file.Path) == "/AGENTS.md" {
			return false, nil
		}
	}

	localPath, err := store.RemotePathToLocal(root, "/AGENTS.md")
	if err != nil {
		return false, err
	}
	if _, err := store.Stat(localPath); err == nil {
		return false, nil
	} else if !isNotExist(err) {
		return false, fmt.Errorf("check AGENTS.md: %w", err)
	}

	body := pulledAgentsFileBody()
	if err := store.WriteFile(localPath, []byte(body), 0o644); err != nil {
		return false, fmt.Errorf("write AGENTS.md: %w", err)
	}

	return true, nil
}

func pulledAgentsFileBody() string {
	return `# Creght Project Agent Notes

This is a Creght project pulled by the Creght CLI.

Before editing this project, read the Creght skill. If the skill is not installed,
install it from this manual:

https://github.com/creght-dev/skills/blob/main/readme.md

Workspace layout:

Local paths mirror remote site paths exactly: page/Index.tsx is the remote
/page/Index.tsx, talizen.config.ts is /talizen.config.ts, and so on. Func
backend code lives under backend/func/; for example backend/func/booking.ts is
the Func with key booking and backend/func/profile/settings.ts is
profile/settings.

Func code is just ordinary site source under backend/func/. It is synced,
versioned, and published together with the site through the normal pull, push,
and dev flows. The only dedicated Func endpoint is invocation, used by
creght func run to test a Func with sample input.

Use the Creght CLI for ongoing maintenance:

The workspace's .creght/state.json records the site ID; creght url prints the
site's preview, live and editor addresses. From the workspace root
or any child directory, pull, diff, and push discover that state file by walking
upward, so do not repeat --site_id or --dir unless targeting a different
workspace explicitly.

` + "```bash" + `
creght pull
creght diff
creght push
` + "```" + `

pull three-way merges remote and local edits; overlapping edits leave git-style
conflict markers in the file. Use creght resolve --list to find them and
creght resolve <path> --ours|--theirs (or edit by hand) before pushing.
`
}

// writeBackupFiles copies path->body contents into a fresh directory under
// .creght/backup/, mirroring the workspace layout, and returns that directory.
// label distinguishes what was backed up (e.g. "local", "remote").
func (store Storage) WriteBackupFiles(root string, label string, files map[string]string) (string, error) {
	backupRoot := filepath.Join(root, StateDirName, "backup")
	if err := store.MkdirAll(backupRoot, 0o755); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	dir, err := store.mkdirTemp(backupRoot, time.Now().Format("20060102-150405")+"-"+label+"-")
	if err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	if err := forFiles(store, slices.Sorted(maps.Keys(files)), func(store Storage, _ int, path string) error {
		localPath, err := store.RemotePathToLocal(dir, path)
		if err != nil {
			return err
		}
		if err := store.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
			return fmt.Errorf("create backup parent dir for %s: %w", path, err)
		}
		if err := store.WriteFile(localPath, []byte(files[path]), 0o644); err != nil {
			return fmt.Errorf("write backup %s: %w", path, err)
		}
		return nil
	}); err != nil {
		return "", err
	}
	return dir, nil
}

// backupOverwrittenLocalFiles backs up local files that are about to be
// overwritten by incoming content and whose current content diverged from the
// recorded base (uncommitted local work). Returns "" when nothing needed it.
func (store Storage) BackupOverwrittenLocalFiles(root string, state WorkspaceState, hasState bool, localFiles map[string]SnapshotEntry, incoming map[string]string) (string, error) {
	candidates := map[string]SnapshotEntry{}
	for path, newBody := range incoming {
		local, ok := localFiles[path]
		if !ok {
			continue
		}
		if base, ok := state.Files[path]; hasState && ok && base.Hash == local.Hash {
			continue
		}
		if local.localPath != "" {
			hash, err := QetagHash([]byte(newBody))
			if err != nil {
				return "", fmt.Errorf("hash incoming %s: %w", path, err)
			}
			if local.Hash == hash {
				continue
			}
		}
		candidates[path] = local
	}
	if err := store.loadLocalBodies(candidates, nil); err != nil {
		return "", err
	}
	toBackup := map[string]string{}
	for path, local := range candidates {
		if local.Body != incoming[path] {
			toBackup[path] = local.Body
		}
	}
	if len(toBackup) == 0 {
		return "", nil
	}
	return store.WriteBackupFiles(root, "local", toBackup)
}

func ShouldSkipLocalPath(root string, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return false
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if shouldSkipLocalPathPart(part) {
			return true
		}
	}

	return false
}

func shouldSkipLocalPathPart(base string) bool {
	if base == "" {
		return false
	}
	if strings.HasPrefix(base, ".") {
		return true
	}

	switch base {
	case "node_modules", "bower_components", "vendor", "dist", "build", "coverage":
		return true
	default:
		return false
	}
}

func IsUTF8FileBody(body []byte) bool {
	return utf8.Valid(body)
}
