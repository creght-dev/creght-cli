package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FileSystem supplies the file operations used by site workspaces. Paths are
// slash-separated and relative to the filesystem root, represented by ".".
type FileSystem interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
	MkdirAll(name string, perm fs.FileMode) error
	Remove(name string) error
}

// ContentHasher provides a cached QetagHash for the current version of a
// known UTF-8 file. A miss falls back to reading and validating the bytes.
type ContentHasher interface {
	ContentHash(ctx context.Context, name string) (hash string, ok bool, err error)
}

// Storage routes workspace I/O to an injected filesystem. Its zero value uses
// native paths and the local disk, preserving the standalone CLI's behavior.
type Storage struct {
	FS              FileSystem
	FileConcurrency int
	ctx             context.Context
	cache           *workspaceCache
}

// WithContext scopes subsequent operations to ctx without changing the
// configured filesystem or concurrency limit.
func (s Storage) WithContext(ctx context.Context) Storage {
	s.ctx = ctx
	return s
}

func (s Storage) context() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// LocalPath converts a portable rooted filesystem name to a native relative path.
func LocalPath(name string) (string, error) {
	if strings.ContainsAny(name, "\\\x00") {
		return "", &fs.PathError{Op: "resolve workspace path", Path: name, Err: fs.ErrInvalid}
	}
	return filepath.Localize(name)
}

func virtualName(name string) (string, error) {
	name = filepath.ToSlash(name)
	if _, err := LocalPath(name); err != nil {
		return "", &fs.PathError{Op: "resolve workspace path", Path: name, Err: fs.ErrInvalid}
	}
	return name, nil
}

func (s Storage) Abs(name string) (string, error) {
	if s.FS != nil {
		// The caller already resolved this path against its virtual cwd.
		_, err := virtualName(name)
		return name, err
	}
	return filepath.Abs(name)
}

func (s Storage) cachedContentHash(name string) (string, bool, error) {
	hasher, ok := s.FS.(ContentHasher)
	if !ok {
		return "", false, nil
	}
	if err := s.context().Err(); err != nil {
		return "", false, err
	}
	name, err := virtualName(name)
	if err != nil {
		return "", false, err
	}
	hash, ok, err := hasher.ContentHash(s.context(), name)
	if err == nil && ok && hash == "" {
		err = errors.New("filesystem returned an empty content hash")
	}
	if err != nil {
		return "", false, fmt.Errorf("get content hash for %s: %w", name, err)
	}
	return hash, ok, nil
}

func (s Storage) ReadFile(name string) ([]byte, error) {
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	if s.FS == nil {
		return os.ReadFile(name)
	}
	name, err := virtualName(name)
	if err != nil {
		return nil, err
	}
	return s.FS.ReadFile(name)
}

func (s Storage) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if err := s.context().Err(); err != nil {
		return err
	}
	defer s.invalidateFile(name)
	if s.FS == nil {
		return os.WriteFile(name, data, perm)
	}
	name, err := virtualName(name)
	if err != nil {
		return err
	}
	return s.FS.WriteFile(name, data, perm)
}

func (s Storage) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	var entries []fs.DirEntry
	var err error
	if s.FS == nil {
		entries, err = os.ReadDir(name)
	} else {
		var virtual string
		virtual, err = virtualName(name)
		if err != nil {
			return nil, err
		}
		entries, err = s.FS.ReadDir(virtual)
	}
	if err == nil {
		s.rememberDirectory(name)
	}
	return entries, err
}

func (s Storage) Stat(name string) (fs.FileInfo, error) {
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	if s.FS == nil {
		return os.Stat(name)
	}
	name, err := virtualName(name)
	if err != nil {
		return nil, err
	}
	return s.FS.Stat(name)
}

func (s Storage) MkdirAll(name string, perm fs.FileMode) error {
	if err := s.context().Err(); err != nil {
		return err
	}
	return s.ensureDirectory(name, perm)
}

func (s Storage) mkdirAll(name string, perm fs.FileMode) error {
	if err := s.context().Err(); err != nil {
		return err
	}
	if s.FS == nil {
		return os.MkdirAll(name, perm)
	}
	name, err := virtualName(name)
	if err != nil {
		return err
	}
	return s.FS.MkdirAll(name, perm)
}

func (s Storage) Remove(name string) error {
	if err := s.context().Err(); err != nil {
		return err
	}
	defer s.invalidateFile(name)
	if s.FS == nil {
		return os.Remove(name)
	}
	name, err := virtualName(name)
	if err != nil {
		return err
	}
	return s.FS.Remove(name)
}

func (s Storage) mkdirTemp(dir string, prefix string) (string, error) {
	if err := s.context().Err(); err != nil {
		return "", err
	}
	if s.FS == nil {
		return os.MkdirTemp(dir, prefix)
	}
	name := filepath.Join(dir, prefix+NewClientID())
	return name, s.MkdirAll(name, 0o700)
}

func (s Storage) walkDir(root string, fn fs.WalkDirFunc) error {
	if err := s.context().Err(); err != nil {
		return err
	}
	if s.FS == nil {
		return filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
			if canceled := s.context().Err(); canceled != nil {
				return canceled
			}
			return fn(name, entry, err)
		})
	}
	info, err := s.Stat(root)
	if err != nil {
		return fn(root, nil, err)
	}
	err = s.walk(root, fs.FileInfoToDirEntry(info), fn)
	if err == fs.SkipAll || err == fs.SkipDir {
		return nil
	}
	return err
}

func (s Storage) walk(name string, entry fs.DirEntry, fn fs.WalkDirFunc) error {
	if err := fn(name, entry, nil); err != nil || !entry.IsDir() {
		return err
	}
	children, err := s.ReadDir(name)
	if err != nil {
		return fn(name, entry, err)
	}
	return s.walkChildren(name, children, fn)
}

func (s Storage) walkChildren(name string, children []fs.DirEntry, fn fs.WalkDirFunc) error {
	children = slices.Clone(children)
	slices.SortFunc(children, func(a, b fs.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
	for _, child := range children {
		if err := s.walk(filepath.Join(name, child.Name()), child, fn); err != nil {
			if err == fs.SkipDir && child.IsDir() {
				continue
			}
			return err
		}
	}
	return nil
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
