package output

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/MohamedElashri/nida/internal/safepath"
)

// LockPreviewSnapshot keeps a published tree stable while a preview opens
// its files. The caller must release it before writing to the client.
func LockPreviewSnapshot(ctx context.Context, siteRoot, target string) (func(), error) {
	siteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(siteRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	path, err := filepath.Rel(siteRoot, target)
	if err != nil {
		return nil, err
	}
	lock, err := waitPublicationLock(ctx, root, safepath.PublicationPreviewLock(path), true)
	if err != nil {
		return nil, fmt.Errorf("lock preview snapshot %q: %w", target, err)
	}
	return sync.OnceFunc(lock.closeSharedSnapshot), nil
}
