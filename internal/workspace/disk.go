package workspace

import (
	"context"
	"github.com/creght-dev/creght-cli/internal/creght"
	"io"
)

// These entry points keep standalone callers on the native filesystem.
func WalkWorkspaceFiles(root string, fn func(localPath string) error) error {
	return (Storage{}).WalkWorkspaceFiles(root, fn)
}

func WriteRemoteFilesToWorkspace(root string, files []creght.File) error {
	return (Storage{}).WriteRemoteFilesToWorkspace(root, files)
}

func EnsurePulledAgentsFile(root string, files []creght.File) (bool, error) {
	return (Storage{}).EnsurePulledAgentsFile(root, files)
}

func BackupOverwrittenLocalFiles(root string, state WorkspaceState, hasState bool, localFiles map[string]SnapshotEntry, incoming map[string]string) (string, error) {
	return (Storage{}).BackupOverwrittenLocalFiles(root, state, hasState, localFiles, incoming)
}

func ReadBaseObject(root string, hash string) (string, bool) {
	return (Storage{}).ReadBaseObject(root, hash)
}

func LoadWorkspaceState(root string) (WorkspaceState, bool, error) {
	return (Storage{}).LoadWorkspaceState(root)
}

func ResolveSiteWorkspace(dir string, siteID string, searchParents bool, requireWorkspace bool) (string, string, error) {
	return (Storage{}).ResolveSiteWorkspace(dir, siteID, searchParents, requireWorkspace)
}

func FindWorkspaceState(start string, searchParents bool) (string, WorkspaceState, bool, error) {
	return (Storage{}).FindWorkspaceState(start, searchParents)
}

func SaveWorkspaceState(root string, siteID string, apiHost string, files map[string]SnapshotEntry) error {
	return (Storage{}).SaveWorkspaceState(root, siteID, apiHost, files)
}

func DropStateFileEntry(root string, remotePath string) error {
	return (Storage{}).DropStateFileEntry(root, remotePath)
}

func LocalFileSnapshot(root string) (map[string]SnapshotEntry, error) {
	return (Storage{}).LocalFileSnapshot(root)
}

func LoadCreghtIgnore(root string) (*creghtIgnore, error) {
	return (Storage{}).LoadCreghtIgnore(root)
}

func Pull(ctx context.Context, client *creght.Client, projectID string, siteID string, dir string, apiHost string, opts PullOptions, out io.Writer) (PullResult, error) {
	return (Storage{}).Pull(ctx, client, projectID, siteID, dir, apiHost, opts, out)
}

func SafePullWorkspace(root string, siteID string, apiHost string, remoteFiles map[string]SnapshotEntry, out io.Writer) (PullOutcome, error) {
	return (Storage{}).SafePullWorkspace(root, siteID, apiHost, remoteFiles, out)
}

func ConflictedFiles(root string) ([]string, error) {
	return (Storage{}).ConflictedFiles(root)
}

func ResolveFile(root string, remotePath string, keepLocal bool) (int, error) {
	return (Storage{}).ResolveFile(root, remotePath, keepLocal)
}

func NewSyncer(client *creght.Client, projectID string, siteID string, dir string, apiHost string, out io.Writer) (*Syncer, error) {
	return (Storage{}).NewSyncer(client, projectID, siteID, dir, apiHost, out)
}

func PullVersionSnapshot(ctx context.Context, client *creght.Client, projectID string, realSiteID string, root string, apiHost string, versionNo int64) (SnapshotResult, error) {
	return (Storage{}).PullVersionSnapshot(ctx, client, projectID, realSiteID, root, apiHost, versionNo)
}
