package safepath

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEscapes(t *testing.T) {
	for rel, want := range map[string]bool{
		"..": true, "../x": true, "a/../..": true, "/abs": true,
		".": false, "a": false, "a/..": false, "..a": false, "a/../b": false,
	} {
		if got := Escapes(rel); got != want {
			t.Errorf("Escapes(%q) = %t, want %t", rel, got, want)
		}
	}
}

func TestWindowsVolumePathsEscape(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path syntax")
	}
	for _, path := range []string{`\rooted`, `C:\abs`, `C:relative`, `\\host\share\abs`} {
		if !Escapes(path) {
			t.Errorf("Escapes(%q) = false, want true", path)
		}
	}
}

func TestOpenFileRequiresRegularRootedSource(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "page.md")
	if err := os.WriteFile(path, []byte("page"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadFile(root, path); err != nil || string(data) != "page" {
		t.Fatalf("read regular source: %q, %v", data, err)
	}
	if _, err := ReadFile(root, root); err == nil {
		t.Fatal("expected a directory to be rejected")
	}
}

func TestReadFileAtRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(nested, "page.md")
	if err := os.WriteFile(file, []byte("page"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "linked.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(nested, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if got, err := ReadFileAt(root, filepath.Join("nested", "page.md")); err != nil || string(got) != "page" {
		t.Fatalf("read regular source: %q, %v", got, err)
	}
	for _, name := range []string{"linked.md", filepath.Join("linked", "page.md"), "nested", "../page.md"} {
		if _, err := ReadFileAt(root, name); err == nil {
			t.Errorf("ReadFileAt accepted %q", name)
		}
	}
}
