package migrate

import (
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestWalkSkipsSpecialFile(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"static/a.txt": "asset"})
	if err := syscall.Mkfifo(filepath.Join(root, "static", "queue"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := &Report{}
	plan := newPlan(root, report)
	var seen []string
	if err := plan.Walk("static", func(rel string) error {
		seen = append(seen, rel)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"static/a.txt"}) {
		t.Errorf("walked %v, want only the regular file", seen)
	}
	if len(report.Notes) != 1 || report.Notes[0].File != "static/queue" || report.Notes[0].Severity != Manual {
		t.Errorf("expected a note for the skipped non-regular file, got %v", report.Notes)
	}
}
