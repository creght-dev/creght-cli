package workspace

import (
	"context"
	"sync"
	"sync/atomic"
)

const defaultFileConcurrency = 8

// forFiles runs one I/O phase. It waits for in-flight calls before returning so
// the next phase (or the caller) can safely use the workspace. FileSystem
// methods have no context parameter, so an individual call may finish after
// cancellation. The worker's Storage checks the context before each call.
func forFiles[T any](store Storage, files []T, run func(Storage, int, T) error) error {
	ctx := store.context()
	workers := store.FileConcurrency
	if workers <= 0 {
		workers = defaultFileConcurrency
	}
	workers = min(workers, len(files))
	if workers <= 1 {
		for i, file := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := run(store, i, file); err != nil {
				return err
			}
		}
		return ctx.Err()
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	store = store.WithContext(ctx)
	var next atomic.Int64
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(files) {
					return
				}
				if err := run(store, i, files[i]); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	group.Wait()
	return context.Cause(ctx)
}
