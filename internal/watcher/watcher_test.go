package watcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSnapshotSkipsOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatalf("mkdir content: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatalf("mkdir public: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "content", "post.md"), []byte("a"), 0o644); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "public", "index.html"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write public: %v", err)
	}

	got, err := snapshot(dir, "public")
	if err != nil {
		t.Fatalf("snapshot returned error: %v", err)
	}
	if _, ok := got["public/index.html"]; ok {
		t.Fatalf("expected output file to be skipped, got %+v", got)
	}
	if _, ok := got["content/post.md"]; !ok {
		t.Fatalf("expected content file in snapshot, got %+v", got)
	}
}

func TestSnapshotSkipsGitDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git", "objects"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatalf("mkdir content: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "blob"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write .git file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "content", "post.md"), []byte("tracked"), 0o644); err != nil {
		t.Fatalf("write content: %v", err)
	}

	got, err := snapshot(dir, "public")
	if err != nil {
		t.Fatalf("snapshot returned error: %v", err)
	}
	if _, ok := got[".git/objects/blob"]; ok {
		t.Fatalf("expected .git file to be skipped, got %+v", got)
	}
	if _, ok := got["content/post.md"]; !ok {
		t.Fatalf("expected content file in snapshot, got %+v", got)
	}
}

func TestSnapshotRejectsSymlinkedOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	_, err := snapshot(dir, filepath.Join("linked", "public"))
	if err == nil {
		t.Fatal("expected symlinked output directory to be rejected")
	}
	if !strings.Contains(err.Error(), "refuse symlink path") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestShouldSkipPathSkipsVCSSegments(t *testing.T) {
	if !shouldSkipPath(filepath.Join("site", ".git"), "") {
		t.Fatal("expected .git directory to be skipped")
	}
	if !shouldSkipPath(filepath.Join("site", ".git", "objects", "pack"), "") {
		t.Fatal("expected path inside .git to be skipped")
	}
	if !shouldSkipPath(filepath.Join("site", "content", ".svn", "entries"), "") {
		t.Fatal("expected path inside .svn to be skipped")
	}
	if shouldSkipPath(filepath.Join("site", "content", "post.md"), "") {
		t.Fatal("did not expect normal content path to be skipped")
	}
}

func TestDiffDetectsChangesAndDeletions(t *testing.T) {
	now := time.Now().UTC()
	previous := map[string]fileState{
		"a.txt": {size: 1, modTime: now},
		"b.txt": {size: 2, modTime: now},
	}
	current := map[string]fileState{
		"a.txt": {size: 2, modTime: now},
		"c.txt": {size: 3, modTime: now},
	}

	got := diff(previous, current)
	want := []string{"a.txt", "b.txt", "c.txt"}
	if len(got) != len(want) {
		t.Fatalf("unexpected diff length: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected diff: got %v want %v", got, want)
		}
	}
}

func TestRunRequiresOnChange(t *testing.T) {
	err := Run(t.Context(), Options{})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestShouldSkipPathSkipsVCSDirectoriesRecursively(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "tmp", "site")
	output := filepath.Join(root, "public")

	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "output root", path: output, want: true},
		{name: "output child", path: filepath.Join(output, "index.html"), want: true},
		{name: "publication state", path: filepath.Join(root, ".nida-build-public", "next", "index.html"), want: true},
		{name: "publication target lock", path: filepath.Join(root, ".nida-target-public"), want: true},
		{name: "publication preview lock", path: filepath.Join(root, ".nida-preview-public"), want: true},
		{name: "ordinary source with similar name", path: filepath.Join(root, "content", ".nida-build-not-output", "post.md"), want: false},
		{name: "git root", path: filepath.Join(root, ".git"), want: true},
		{name: "git nested", path: filepath.Join(root, ".git", "objects", "ab"), want: true},
		{name: "regular dotfile", path: filepath.Join(root, ".gitignore"), want: false},
		{name: "content file", path: filepath.Join(root, "content", "post.md"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldSkipPath(tt.path, output); got != tt.want {
				t.Fatalf("shouldSkipPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestSnapshotSkipsGitDirectoryButKeepsDotfiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatalf("mkdir content: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git", "objects"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "content", "post.md"), []byte("a"), 0o644); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "pack"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write git object: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("public"), 0o644); err != nil {
		t.Fatalf("write dotfile: %v", err)
	}

	got, err := snapshot(dir, "public")
	if err != nil {
		t.Fatalf("snapshot returned error: %v", err)
	}
	if _, ok := got[".git/objects/pack"]; ok {
		t.Fatalf("expected .git file to be skipped, got %+v", got)
	}
	if _, ok := got[".gitignore"]; !ok {
		t.Fatalf("expected .gitignore to be included, got %+v", got)
	}
	if _, ok := got["content/post.md"]; !ok {
		t.Fatalf("expected content file in snapshot, got %+v", got)
	}
}

func TestRunReportsAtomicSavesToExternalConfig(t *testing.T) {
	siteRoot := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "preview.toml")
	if err := os.WriteFile(configPath, []byte("title = 'before'"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan []string, 8)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			SiteRoot:     siteRoot,
			OutputDir:    "public",
			ConfigPath:   configPath,
			PollInterval: 20 * time.Millisecond,
			OnChange:     func(paths []string) { events <- paths },
		})
	}()
	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	// Retry an atomic save if the scheduler let the first save precede
	// watcher initialization.
	for {
		select {
		case <-ctx.Done():
			t.Fatal("external config change was not reported")
		case err := <-done:
			t.Fatalf("watcher exited before seeing the config change: %v", err)
		case paths := <-events:
			if len(paths) != 1 || paths[0] != configPath {
				t.Fatalf("unexpected paths: %v", paths)
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			return
		case <-ticker.C:
			tmp := configPath + ".tmp"
			if err := os.WriteFile(tmp, []byte("title = 'after'"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, configPath); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRunReportsSourceEditAfterReadiness(t *testing.T) {
	siteRoot := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan struct{})
	events := make(chan []string, 4)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			SiteRoot:     siteRoot,
			OutputDir:    "public",
			PollInterval: 20 * time.Millisecond,
			OnReady:      func() { close(ready) },
			OnChange:     func(paths []string) { events <- paths },
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("watcher exited before readiness: %v", err)
	case <-ctx.Done():
		t.Fatal("watcher did not become ready")
	}
	if err := os.WriteFile(filepath.Join(siteRoot, "changed.md"), []byte("new contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case paths := <-events:
		if len(paths) != 1 || paths[0] != "changed.md" {
			t.Fatalf("unexpected paths: %v", paths)
		}
	case <-ctx.Done():
		t.Fatal("source edit was lost")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotDiffDetectsReplacementWithSameMetadata(t *testing.T) {
	siteRoot := t.TempDir()
	path := filepath.Join(siteRoot, "post.md")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := snapshot(siteRoot, "public")
	if err != nil {
		t.Fatal(err)
	}
	modTime := before["post.md"].modTime
	replacement := filepath.Join(siteRoot, "replacement")
	if err := os.WriteFile(replacement, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	after, err := snapshot(siteRoot, "public")
	if err != nil {
		t.Fatal(err)
	}
	if changes := diff(before, after); len(changes) != 1 || changes[0] != "post.md" {
		t.Fatalf("atomic replacement was missed: %v", changes)
	}
}

func TestRunTracksConfigAfterSymlinkRetarget(t *testing.T) {
	siteRoot := t.TempDir()
	inTree := filepath.Join(siteRoot, "initial.toml")
	external := filepath.Join(t.TempDir(), "preview.toml")
	for _, path := range []string{inTree, external} {
		if err := os.WriteFile(path, []byte("title = 'before'"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(siteRoot, "config.toml")
	if err := os.Symlink(inTree, configPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan struct{})
	events := make(chan []string, 16)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			SiteRoot: siteRoot, ConfigPath: configPath, OutputDir: "public",
			PollInterval: 20 * time.Millisecond,
			OnReady:      func() { close(ready) },
			OnChange:     func(paths []string) { events <- paths },
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("watcher exited before readiness: %v", err)
	case <-ctx.Done():
		t.Fatal("watcher did not become ready")
	}
	next := filepath.Join(siteRoot, "config.new")
	if err := os.Symlink(external, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, configPath); err != nil {
		t.Fatal(err)
	}

	waitForConfigEvent := func() {
		t.Helper()
		for {
			select {
			case paths := <-events:
				if len(paths) == 1 && paths[0] == configPath {
					return
				}
			case <-ctx.Done():
				t.Fatal("external config event was not reported")
			}
		}
	}
	waitForConfigEvent()
	if err := os.WriteFile(external, []byte("title = 'edited outside the site'"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForConfigEvent()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRunTracksConfigRetargetThroughExternalLink(t *testing.T) {
	siteRoot, outside := t.TempDir(), t.TempDir()
	first, second := filepath.Join(siteRoot, "first.toml"), filepath.Join(siteRoot, "second.toml")
	for path, body := range map[string]string{first: "title = 'first'", second: "title = 'second'"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	selected := filepath.Join(siteRoot, "config.toml")
	link := filepath.Join(outside, "current.toml")
	if err := os.Symlink(first, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(link, selected); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready, events, done := make(chan struct{}), make(chan []string, 4), make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			SiteRoot: siteRoot, ConfigPath: selected, OutputDir: "public",
			PollInterval: 20 * time.Millisecond,
			OnReady:      func() { close(ready) },
			OnChange: func(paths []string) {
				select {
				case events <- paths:
				case <-ctx.Done():
				}
			},
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("watcher exited before readiness: %v", err)
	case <-ctx.Done():
		t.Fatal("watcher did not become ready")
	}

	replacement := filepath.Join(outside, "replacement.toml")
	if err := os.Symlink(second, replacement); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, link); err != nil {
		t.Fatal(err)
	}
	select {
	case paths := <-events:
		if !slices.Equal(paths, []string{selected}) {
			t.Errorf("changed paths = %v, want the selected config", paths)
		}
	case err := <-done:
		t.Fatalf("watcher exited before observing the config change: %v", err)
	case <-ctx.Done():
		t.Fatal("external link retarget did not notify the config watcher")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPollingRecoveryCatchesChangeBeforeInitialSnapshot(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{"native watch failure", errors.New("could not register new directory")},
		{"event queue overflow", errEventOverflow},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "post.md")
			if err := os.WriteFile(file, []byte("old content"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			var ready int
			var noticed error
			var paths []string
			var observed []byte
			opts := Options{
				SiteRoot:     root,
				PollInterval: time.Hour, // The initial snapshot absorbs the unreported change.
				OnReady:      func() { ready++ },
				OnError:      func(err error) { noticed = err },
				OnChange: func(changed []string) {
					paths = changed
					var err error
					observed, err = os.ReadFile(file)
					if err != nil {
						t.Error(err)
					}
					cancel()
				},
			}
			failAfterChange := func(_ context.Context, opts Options) error {
				opts.OnReady()
				if err := os.WriteFile(file, []byte("new content"), 0o644); err != nil {
					t.Fatal(err)
				}
				return test.err
			}
			if err := runSiteWatcher(ctx, opts, failAfterChange); err != nil {
				t.Fatal(err)
			}
			if ready != 1 || !errors.Is(noticed, test.err) || len(paths) != 1 || paths[0] != "." || string(observed) != "new content" {
				t.Fatalf("ready=%d error=%v paths=%v content=%q", ready, noticed, paths, observed)
			}
		})
	}
}
