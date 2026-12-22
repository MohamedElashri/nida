package output

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/gofrs/flock"
)

const snapshotLockName = "preview.lock"

// LockPreviewSnapshot keeps a published tree stable while a preview opens
// its files. The caller must release it before writing to the client.
func LockPreviewSnapshot(ctx context.Context, siteRoot, target string) (func(), error) {
	state := safepath.PublicationStatePath(target)
	if !safepath.IsPublicationState(siteRoot, state) {
		return func() {}, nil
	}
	dir, err := safepath.OpenDirectory(siteRoot, state)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	lock, err := openSnapshotLock(dir)
	if err != nil {
		return nil, err
	}
	if _, err := lock.TryRLockContext(ctx, 5*time.Millisecond); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("lock preview snapshot %q: %w", target, err)
	}
	return sync.OnceFunc(func() { _ = lock.Close() }), nil
}

func openSnapshotLock(journal *os.Root) (*flock.Flock, error) {
	if err := preparePublicationLock(journal, snapshotLockName); err != nil {
		return nil, err
	}
	return flock.New(filepath.Join(journal.Name(), snapshotLockName), flock.SetFlag(os.O_RDWR)), nil
}
