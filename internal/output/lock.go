package output

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
)

type publicationLock struct {
	dir  *os.Root
	name string
	file *os.File
}

func lockPublication(root *os.Root, path, destination string, target bool) (*publicationLock, error) {
	for {
		lock, err := tryPublicationLock(root, path, true, false)
		if err != nil {
			return nil, fmt.Errorf("lock %q for publication: %w", destination, err)
		}
		if lock != nil {
			return lock, nil
		}
		if !target {
			break
		}
		// Overlap checks briefly hold shared target locks. If a probe won
		// the race, retry so it cannot strand a lock file we just created.
		probe, err := tryPublicationLock(root, path, false, true)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if probe == nil {
			break
		}
		if err := probe.close(false); err != nil {
			return nil, err
		}
		time.Sleep(time.Millisecond)
	}
	return nil, fmt.Errorf("%w %q", ErrPublicationBusy, destination)
}

func tryPublicationLock(root *os.Root, path string, create, shared bool) (*publicationLock, error) {
	dir, err := safepath.OpenDirectoryAt(root, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	file, err := tryLockAt(dir, name, create, shared)
	if err != nil || file == nil {
		_ = dir.Close()
		return nil, err
	}
	return &publicationLock{dir: dir, name: name, file: file}, nil
}

func tryLockAt(dir *os.Root, name string, create, shared bool) (*os.File, error) {
	for attempt := 0; ; attempt++ {
		file, err := tryCurrentLockAt(dir, name, create, shared)
		if !retryLockFile(err) || attempt == 20 {
			return file, err
		}
		time.Sleep(time.Millisecond)
	}
}

func tryCurrentLockAt(dir *os.Root, name string, create, shared bool) (*os.File, error) {
	for {
		if create {
			file, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				if err := file.Close(); err != nil {
					return nil, err
				}
			} else if !os.IsExist(err) {
				return nil, err
			}
		}
		info, err := dir.Lstat(name)
		if create && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() != 0 {
			return nil, fmt.Errorf("publication lock %q must be a regular file and be empty", name)
		}
		flags := os.O_RDWR
		if shared {
			flags = os.O_RDONLY
		}
		file, err := dir.OpenFile(name, flags, 0)
		if create && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		locked, err := tryFileLock(file, shared)
		if err != nil || !locked {
			_ = file.Close()
			return nil, err
		}
		current, err := dir.Lstat(name)
		opened, statErr := file.Stat()
		if err == nil && statErr == nil && os.SameFile(current, opened) && os.SameFile(info, opened) {
			return file, nil
		}
		// A publisher can unlink a lock while another process already has it
		// open. Only the inode still named by the lock path can admit work.
		_ = file.Close()
		if statErr != nil || (err != nil && !os.IsNotExist(err)) {
			return nil, errors.Join(err, statErr)
		}
	}
}

func (l *publicationLock) close(remove bool) error {
	var err error
	if remove {
		err = l.dir.Remove(l.name)
	}
	return errors.Join(err, l.file.Close(), l.dir.Close())
}

func (l *publicationLock) closeSharedSnapshot() {
	defer l.dir.Close()
	_ = l.file.Close()
	// Retire the lock only if no other reader or publisher still holds it.
	file, err := tryLockAt(l.dir, l.name, false, false)
	if err == nil && file != nil {
		defer file.Close()
		_ = l.dir.Remove(l.name)
	}
}

func waitPublicationLock(ctx context.Context, root *os.Root, path string, shared bool) (*publicationLock, error) {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := tryPublicationLock(root, path, true, shared)
		if err != nil || lock != nil {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}
