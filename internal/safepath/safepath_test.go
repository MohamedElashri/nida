package safepath

import (
	"os"
	"path/filepath"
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
