package workspace

import (
	"io/fs"
	"path/filepath"
	"sync"
)

// workspaceCache holds only facts learned during one command. Callers already
// serialize operations that modify the same workspace.
type workspaceCache struct {
	metadata sync.Map // absolute or virtual path -> metadataRead
	dirs     sync.Map // absolute or virtual path -> *directorySetup
}

type metadataRead struct {
	data []byte
	err  error
}

type directorySetup struct {
	once sync.Once
	err  error
}

var existingDirectory = sync.OnceValue(func() *directorySetup {
	dir := new(directorySetup)
	dir.once.Do(func() {})
	return dir
})

// WithWorkspaceCache creates a command-scoped cache if the caller has not
// already provided one. Do not retain the returned Storage across commands.
func (s Storage) WithWorkspaceCache() Storage {
	if s.cache == nil {
		s.cache = &workspaceCache{}
	}
	return s
}

func (s Storage) cachePath(name string) string {
	if s.FS == nil {
		if absolute, err := filepath.Abs(name); err == nil {
			return absolute
		}
	}
	return filepath.Clean(name)
}

func (s Storage) readMetadata(name string) ([]byte, error) {
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	if s.cache == nil {
		return s.ReadFile(name)
	}
	key := s.cachePath(name)
	if value, ok := s.cache.metadata.Load(key); ok {
		read := value.(metadataRead)
		return read.data, read.err
	}
	body, err := s.ReadFile(name)
	if err == nil || isNotExist(err) {
		s.cache.metadata.Store(key, metadataRead{data: body, err: err})
	}
	if err == nil {
		s.rememberDirectory(filepath.Dir(name))
	}
	return body, err
}

func (s Storage) rememberDirectory(name string) {
	if s.cache != nil {
		s.cache.dirs.LoadOrStore(s.cachePath(name), existingDirectory())
	}
}

func (s Storage) invalidateFile(name string) {
	if s.cache != nil {
		key := s.cachePath(name)
		s.cache.metadata.Delete(key)
		s.cache.dirs.Delete(key)
	}
}

func (s Storage) ensureDirectory(name string, perm fs.FileMode) error {
	if s.cache == nil {
		return s.mkdirAll(name, perm)
	}
	key := s.cachePath(name)
	value, _ := s.cache.dirs.LoadOrStore(key, new(directorySetup))
	setup := value.(*directorySetup)
	setup.once.Do(func() {
		setup.err = s.mkdirAll(name, perm)
		s.cache.metadata.Delete(key)
	})
	if setup.err != nil {
		s.cache.dirs.CompareAndDelete(key, setup)
	}
	return setup.err
}
