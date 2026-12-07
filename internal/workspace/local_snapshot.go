package workspace

import "fmt"

// LocalFileSnapshot reads local bodies for callers that need the content.
func (store Storage) LocalFileSnapshot(root string) (map[string]SnapshotEntry, error) {
	return store.localFileSnapshot(root, "", false)
}

func (store Storage) localFileIndex(root string) (map[string]SnapshotEntry, error) {
	return store.localFileSnapshot(root, "", true)
}

// LocalFileEntry reads only the requested file. If useHash is set and the
// filesystem supplies its hash, callers can load its body separately.
func (store Storage) LocalFileEntry(root, remotePath string, useHash bool) (SnapshotEntry, bool, error) {
	files, err := store.localFileSnapshot(root, remotePath, useHash)
	entry, ok := files[remotePath]
	return entry, ok, err
}

func (store Storage) localFileSnapshot(root, onlyPath string, useHash bool) (map[string]SnapshotEntry, error) {
	var paths []string
	err := store.walkWorkspaceFiles(root, onlyPath, func(path string) error {
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	entries := make([]SnapshotEntry, len(paths))
	err = forFiles(store, paths, func(store Storage, i int, path string) error {
		remotePath, err := LocalPathToRemote(root, path)
		if err != nil {
			return err
		}
		entries[i], err = store.localFileEntry(path, remotePath, useHash)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]SnapshotEntry, len(entries))
	for _, entry := range entries {
		if entry.Path != "" {
			out[entry.Path] = entry
		}
	}
	return out, nil
}

func (store Storage) localFileEntry(path, remotePath string, useHash bool) (SnapshotEntry, error) {
	if useHash {
		hash, ok, err := store.cachedContentHash(path)
		if err != nil {
			return SnapshotEntry{}, err
		}
		if ok {
			return SnapshotEntry{Path: remotePath, Hash: hash, localPath: path}, nil
		}
	}

	body, err := store.ReadFile(path)
	if err != nil {
		return SnapshotEntry{}, fmt.Errorf("read %s: %w", path, err)
	}
	if !IsUTF8FileBody(body) {
		return SnapshotEntry{}, nil
	}
	hash, err := QetagHash(body)
	if err != nil {
		return SnapshotEntry{}, fmt.Errorf("hash %s: %w", path, err)
	}
	return SnapshotEntry{Path: remotePath, Hash: hash, Body: string(body)}, nil
}

// LoadLocalBody reads a deferred body and checks that it still matches the
// cached version used for planning. Eager entries already contain their body.
func (store Storage) LoadLocalBody(entry SnapshotEntry) (SnapshotEntry, error) {
	if entry.localPath == "" {
		return entry, nil
	}
	read, err := store.localFileEntry(entry.localPath, entry.Path, false)
	if err != nil {
		return SnapshotEntry{}, err
	}
	if read.Path == "" {
		return SnapshotEntry{}, fmt.Errorf("read %s: cached content hash marked a non-UTF-8 file as text", entry.Path)
	}
	if read.Hash != entry.Hash {
		return SnapshotEntry{}, fmt.Errorf("read %s: content hash differs from cached hash; retry after refreshing the file or cache", entry.Path)
	}
	return read, nil
}

// loadLocalBodies fills deferred entries before a plan that needs those
// bodies. Planning callbacks stay pure and all reads use the same worker limit.
func (store Storage) loadLocalBodies(files map[string]SnapshotEntry, needsBody func(SnapshotEntry) bool) error {
	var pending []SnapshotEntry
	for _, file := range files {
		if file.localPath != "" && (needsBody == nil || needsBody(file)) {
			pending = append(pending, file)
		}
	}
	if err := forFiles(store, pending, func(store Storage, i int, entry SnapshotEntry) error {
		var err error
		pending[i], err = store.LoadLocalBody(entry)
		return err
	}); err != nil {
		return err
	}
	for _, entry := range pending {
		files[entry.Path] = entry
	}
	return nil
}
