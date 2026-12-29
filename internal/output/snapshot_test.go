package output

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestPreviewSnapshotLockSurvivesConcurrentCleanup(t *testing.T) {
	const readers = 4
	root := t.TempDir()
	const destination = "public"
	target := filepath.Join(root, destination)
	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	var group sync.WaitGroup
	defer func() {
		cancel()
		group.Wait()
	}()
	failures := make(chan error, readers)
	for range readers {
		group.Go(func() {
			for range 75 {
				release, err := LockPreviewSnapshot(ctx, root, target)
				if err != nil {
					failures <- err
					return
				}
				release()
			}
		})
	}
	for range 30 {
		lock, err := waitPublicationLock(ctx, handle, safepath.PublicationPreviewLock(destination), false)
		if err != nil {
			t.Fatal(err)
		}
		if err := lock.close(true); err != nil {
			t.Fatal(err)
		}
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	assertPublicationStateRemoved(t, root, target)
}
