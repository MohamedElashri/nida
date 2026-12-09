package output

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestPublishRefusesExistingRegularFile(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.OutputDir = "notes.txt"
	name := filepath.Join(root, cfg.OutputDir)
	if err := os.WriteFile(name, []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("started generation with invalid destination")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "must be a directory") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := CheckPlan(root, cfg, ""); err == nil {
		t.Fatal("check accepted a regular file as output")
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "notes" {
		t.Fatalf("destination changed: %q, %v", data, err)
	}
}

func TestPublishRecoversInterruptedReplacement(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	state := filepath.Join(root, safepath.PublicationStatePath(cfg.OutputDir))
	target := filepath.Join(root, cfg.OutputDir)
	sentinel := errors.New("generation failed")
	publish := func(text string) error {
		return Publish(root, cfg, "", func(plan *Plan, _ string) error {
			return plan.Emit("index.html", "page", strings.NewReader(text))
		})
	}
	if err := publish("previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, filepath.Join(state, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(state, "next"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		data, err := os.ReadFile(filepath.Join(target, "index.html"))
		if err != nil || string(data) != "previous" {
			t.Fatalf("previous output was not restored: %q, %v", data, err)
		}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := publish("replacement"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "index.html")); err != nil || string(data) != "replacement" {
		t.Fatalf("replacement output missing: %q, %v", data, err)
	}
}

func TestPublishSerializesWriters(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		err := Publish(root, cfg, "", func(*Plan, string) error {
			t.Fatal("concurrent generation acquired the same output")
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "another build") {
			t.Fatalf("unexpected concurrent build error: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationRejectsSourceInsideRecoveryState(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.DataDir = filepath.Join(safepath.PublicationStatePath(cfg.OutputDir), "previous")
	source := filepath.Join(root, cfg.DataDir)
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "settings.toml"), []byte("word = \"keep\""), 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Dir(source)
	if err := os.WriteFile(filepath.Join(state, "owner"), []byte(safepath.PublicationMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "data_dir") {
		t.Fatalf("check should reject a source in the publication state: %v", err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("generation started with an unsafe source")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "data_dir") {
		t.Fatalf("build should reject a source in the publication state: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, "settings.toml")); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationRejectsAliasOfRecoveryState(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	state := filepath.Join(root, safepath.PublicationStatePath(cfg.OutputDir))
	source := filepath.Join(state, "previous")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = "data-alias"
	if err := os.Symlink(source, filepath.Join(root, cfg.DataDir)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "data_dir") {
		t.Fatalf("check should reject an alias of recovery state: %v", err)
	}
}

func TestPreviewCanReuseOutputOnlyWithMatchingVisibility(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.Drafts = true
	if err := Publish(root, cfg, "", func(_ *Plan, _ string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, cfg.OutputDir)
	if !CanServePublished(root, output, cfg) {
		t.Fatal("matching publication was not reusable")
	}
	cfg.Drafts = false
	if CanServePublished(root, output, cfg) {
		t.Fatal("preview exposed a build that included drafts")
	}
}
