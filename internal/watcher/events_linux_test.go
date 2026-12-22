//go:build linux

package watcher

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestEventWatcherFollowsDirectoryMoves covers directories renamed and
// renamed back, replaced, and moved in with files already inside.
func TestEventWatcherFollowsDirectoryMoves(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	content := filepath.Join(root, "content")
	for _, dir := range []string{filepath.Join(content, "a"), filepath.Join(outside, "in", "sub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	changes := watchChanges(t, root)
	expect := func(want ...string) {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		var seen []string
		for {
			select {
			case paths := <-changes:
				seen = append(seen, paths...)
				if !slices.ContainsFunc(want, func(path string) bool { return !slices.Contains(seen, path) }) {
					return
				}
			case <-timer.C:
				t.Fatalf("wanted events for %v, saw %v", want, seen)
			}
		}
	}
	write := func(full string) {
		t.Helper()
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}

	// Renamed and straight back.
	move(filepath.Join(content, "a"), filepath.Join(content, "b"))
	move(filepath.Join(content, "b"), filepath.Join(content, "a"))
	// An event in the parent confirms the watcher processed the preceding moves.
	write(filepath.Join(content, "after-move.md"))
	expect("content/after-move.md")
	write(filepath.Join(content, "a", "one.md"))
	expect("content/a/one.md")

	// Moved away and replaced by a new directory.
	move(filepath.Join(content, "a"), filepath.Join(content, "old"))
	if err := os.Mkdir(filepath.Join(content, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(content, "after-replacement.md"))
	expect("content/after-replacement.md")
	write(filepath.Join(content, "a", "two.md"))
	expect("content/a/two.md")

	// Moved in with a subdirectory.
	write(filepath.Join(outside, "in", "sub", "existing.md"))
	move(filepath.Join(outside, "in"), filepath.Join(content, "in"))
	expect("content/in", "content/in/sub/existing.md")
	write(filepath.Join(content, "in", "sub", "three.md"))
	expect("content/in/sub/three.md")
}

func TestEventWatcherReportsOpenAndCompletedWrites(t *testing.T) {
	root := t.TempDir()
	file, err := os.Create(filepath.Join(root, "post.md"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	changes := watchChanges(t, root)
	wait := func() {
		t.Helper()
		select {
		case paths := <-changes:
			if !slices.Equal(paths, []string{"post.md"}) {
				t.Fatalf("unexpected changes: %v", paths)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("watcher did not report the write")
		}
	}

	if _, err := file.WriteString("First half."); err != nil {
		t.Fatal(err)
	}
	wait()
	if _, err := file.WriteString(" Second half."); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	wait()
}

func watchChanges(t *testing.T, root string) <-chan []string {
	t.Helper()
	ctx := t.Context()
	ready := make(chan struct{})
	changes := make(chan []string, 4)
	done := make(chan error, 1)
	go func() {
		done <- runEventWatcher(ctx, Options{
			SiteRoot: root, OutputDir: "public",
			OnReady: func() { close(ready) },
			OnChange: func(paths []string) {
				select {
				case changes <- paths:
				case <-ctx.Done():
				}
			},
		})
	}()
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("watcher: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("watcher did not shut down")
		}
	})
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not start")
	}
	return changes
}
