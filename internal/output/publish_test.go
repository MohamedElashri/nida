package output

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/gofrs/flock"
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
	cfg.ContentDir = "."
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
	// Legacy and signed publications use the same unqualified output marker.
	if err := os.WriteFile(filepath.Join(target, safepath.PublicationOutputMarker), []byte(safepath.PublicationMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	makeRecoveryJournal(t, target)
	if err := os.Rename(target, filepath.Join(state, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(state, "next"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPlan(root, cfg, ""); err != nil {
		t.Fatalf("check rejected a recoverable publication: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("check changed the target: %v", err)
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
	assertPublicationStateRemoved(t, root, target)
}

func TestPublicationRecoversWithAnExistingFinalDirectory(t *testing.T) {
	for _, test := range []struct {
		name, final string
	}{
		{"empty", ""},
		{"ambiguous", "unrelated file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := config.DefaultSiteConfig()
			target := filepath.Join(root, cfg.OutputDir)
			previous := filepath.Join(safepath.PublicationStatePath(target), "previous")
			if err := Publish(root, cfg, "", func(plan *Plan, _ string) error {
				return plan.Emit("index.html", "page", strings.NewReader("last complete output"))
			}); err != nil {
				t.Fatal(err)
			}
			makeRecoveryJournal(t, target)
			if err := os.Rename(target, previous); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if test.final != "" {
				if err := os.WriteFile(filepath.Join(target, "other.txt"), []byte(test.final), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, checkErr := CheckPlan(root, cfg, "")
			if (test.final == "") != (checkErr == nil) {
				t.Fatalf("check returned %v", checkErr)
			}
			sentinel := errors.New("generation stopped")
			err := Publish(root, cfg, "", func(*Plan, string) error { return sentinel })
			if test.final == "" {
				if !errors.Is(err, sentinel) {
					t.Fatalf("expected generation to start after recovery: %v", err)
				}
				if data, err := os.ReadFile(filepath.Join(target, "index.html")); err != nil || string(data) != "last complete output" {
					t.Fatalf("last output was not restored: %q, %v", data, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "cannot determine which output is current") {
				t.Fatalf("expected an ambiguous recovery error: %v", err)
			}
			for dir, want := range map[string]string{filepath.Join(target, "other.txt"): test.final, filepath.Join(previous, "index.html"): "last complete output"} {
				if data, err := os.ReadFile(dir); err != nil || string(data) != want {
					t.Errorf("recovery changed %q: %q, %v", dir, data, err)
				}
			}
		})
	}
}

func TestPublicationProtectsRootLevelInputs(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(*config.SiteConfig)
	}{
		{"content", func(cfg *config.SiteConfig) { cfg.ContentDir = "." }},
		{"templates", func(cfg *config.SiteConfig) { cfg.TemplateDir = "." }},
		{"data", func(cfg *config.SiteConfig) { cfg.DataDir = "." }},
		{"themes", func(cfg *config.SiteConfig) { cfg.ThemesDir = "." }},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := config.DefaultSiteConfig()
			test.set(&cfg)
			target := filepath.Join(root, cfg.OutputDir)
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := CheckPlan(root, cfg, ""); err != nil {
				t.Fatalf("check rejected empty output: %v", err)
			}
			state := safepath.PublicationStatePath(target)
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Fatalf("check created publication state: %v", err)
			}
			file := filepath.Join(target, "source.txt")
			if err := os.WriteFile(file, []byte("source"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
				t.Fatalf("check accepted source as output: %v", err)
			}
			if err := Publish(root, cfg, "", func(*Plan, string) error {
				t.Fatal("generation started with source as output")
				return nil
			}); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
				t.Fatalf("build accepted source as output: %v", err)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "source" {
				t.Fatalf("source changed: %q, %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(state, "owner")); !os.IsNotExist(err) {
				t.Fatalf("refused build claimed the journal: %v", err)
			}
		})
	}
}

func TestPublicationProtectsUnownedRootLayoutRecoveryTree(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.DataDir = "."
	target := filepath.Join(root, cfg.OutputDir)
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error { return nil }); err != nil {
		t.Fatalf("cannot publish into an empty directory: %v", err)
	}
	makeRecoveryJournal(t, target)
	previous := filepath.Join(safepath.PublicationStatePath(target), "previous")
	if err := os.Mkdir(previous, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(previous, "settings.toml")
	if err := os.WriteFile(file, []byte("word = 'keep'"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
		t.Fatalf("check accepted an unowned recovery tree: %v", err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("generation started with an unowned recovery tree")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
		t.Fatalf("build accepted an unowned recovery tree: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "word = 'keep'" {
		t.Fatalf("recovery tree changed: %q, %v", data, err)
	}
}

func TestPublicationRechecksRootLayoutOutputBeforePromotion(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.ContentDir = "."
	target := filepath.Join(root, cfg.OutputDir)
	file := filepath.Join(target, "source.md")
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		if err := os.Mkdir(target, 0o755); err != nil {
			return err
		}
		return os.WriteFile(file, []byte("source"), 0o644)
	}); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
		t.Fatalf("build replaced an unowned directory created during generation: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "source" {
		t.Fatalf("source changed: %q, %v", data, err)
	}
}

func TestPublishSerializesWriters(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	if _, err := CheckPlan(root, cfg, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, safepath.PublicationLockPath)); !os.IsNotExist(err) {
		t.Fatalf("check touched the site publication lock: %v", err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		for _, target := range []string{cfg.OutputDir, "other"} {
			other := cfg
			other.OutputDir = target
			err := Publish(root, other, "", func(*Plan, string) error {
				t.Fatal("concurrent generation acquired the site publication lock")
				return nil
			})
			if !errors.Is(err, ErrPublicationBusy) || !strings.Contains(err.Error(), "another build") {
				t.Fatalf("unexpected concurrent build error for %q: %v", target, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg.OutputDir = "other"
	if err := Publish(root, cfg, "", func(*Plan, string) error { return nil }); err != nil {
		t.Fatalf("publishing to a disjoint output after the first build: %v", err)
	}
	assertPublicationStateRemoved(t, root, filepath.Join(root, cfg.OutputDir))
}

func TestTargetPublicationWaitsForOverlapProbe(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := safepath.PublicationTargetLock("public")
	probe, err := tryPublicationLock(root, name, true, true)
	if err != nil || probe == nil {
		t.Fatalf("acquire overlap probe: %v", err)
	}
	result := make(chan error, 1)
	go func() {
		lock, err := lockPublication(root, name, "public", true)
		if err == nil {
			err = lock.close(true)
		}
		result <- err
	}()
	select {
	case err := <-result:
		_ = probe.close(false)
		t.Fatalf("publication returned while a probe held the lock: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	if err := probe.close(false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publication did not acquire the target lock after the probe left")
	}
	if _, err := root.Lstat(name); !os.IsNotExist(err) {
		t.Fatalf("publication left the target lock behind: %v", err)
	}
}

func TestPublishRecoversAfterProcessExit(t *testing.T) {
	const childRoot = "NIDA_TEST_INTERRUPTED_SITE"
	cfg := config.DefaultSiteConfig()
	if root := os.Getenv(childRoot); root != "" {
		err := Publish(root, cfg, "", func(plan *Plan, _ string) error {
			if err := plan.Emit("index.html", "page", strings.NewReader("interrupted")); err != nil {
				return err
			}
			fmt.Println("publication staged")
			_, err := io.Copy(io.Discard, os.Stdin)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	target := filepath.Join(root, cfg.OutputDir)
	publish := func(body string) error {
		return Publish(root, cfg, "", func(plan *Plan, _ string) error {
			return plan.Emit("index.html", "page", strings.NewReader(body))
		})
	}
	if err := publish("original"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPublishRecoversAfterProcessExit$")
	cmd.Env = append(os.Environ(), childRoot+"="+root)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "publication staged" {
		t.Fatalf("child did not stage a publication: %q, %v", line, err)
	}
	if err := publish("must wait"); !errors.Is(err, ErrPublicationBusy) {
		t.Fatalf("concurrent process did not hold the site lock: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("interrupted build exited successfully")
	}
	staged := filepath.Join(safepath.PublicationStatePath(target), "next", "index.html")
	if data, err := os.ReadFile(staged); err != nil || string(data) != "interrupted" {
		t.Fatalf("missing interrupted stage: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "index.html")); err != nil || string(data) != "original" {
		t.Fatalf("interrupted build changed the publication: %q, %v", data, err)
	}
	if err := publish("replacement"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "index.html")); err != nil || string(data) != "replacement" {
		t.Fatalf("replacement output missing: %q, %v", data, err)
	}
	assertPublicationStateRemoved(t, root, target)
}

func TestPublishSerializesSitesSharingATarget(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "nested")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	outer, inner := config.DefaultSiteConfig(), config.DefaultSiteConfig()
	outer.OutputDir = filepath.Join("nested", inner.OutputDir)
	if err := Publish(root, outer, "", func(plan *Plan, _ string) error {
		if err := Publish(child, inner, "", func(*Plan, string) error {
			t.Fatal("another site acquired the shared publication target")
			return nil
		}); err == nil || !strings.Contains(err.Error(), "another build is publishing") {
			t.Fatalf("unexpected shared publication error: %v", err)
		}
		return plan.Emit("index.html", "page", strings.NewReader("outer output"))
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, outer.OutputDir, "index.html")); err != nil || string(data) != "outer output" {
		t.Fatalf("outer output changed: %q, %v", data, err)
	}
	target := filepath.Join(root, outer.OutputDir)
	if !CanServePublished(root, target, outer) || CanServePublished(child, target, inner) {
		t.Fatal("preview marker did not identify the outer publisher")
	}
	if err := Publish(child, inner, "", func(*Plan, string) error { return nil }); err != nil {
		t.Fatalf("another site cannot publish after release: %v", err)
	}
	if !CanServePublished(child, target, inner) || CanServePublished(root, target, outer) {
		t.Fatal("preview accepted output from a different site root")
	}
	assertPublicationStateRemoved(t, root, target)
	assertPublicationStateRemoved(t, child, target)
}

func TestPublicationProtectsNestedSiteSources(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	target := filepath.Join(root, cfg.OutputDir)
	if err := Publish(root, cfg, "", func(*Plan, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(target, "embedded")
	configPath := filepath.Join(nested, config.DefaultConfigName)
	configBody := []byte("base_url = 'https://example.com/'\ntitle = 'Nested site'\npaginate = 'invalid setting'\n")
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		if err := os.MkdirAll(filepath.Join(nested, cfg.ContentDir), 0o755); err != nil {
			return err
		}
		return os.WriteFile(configPath, configBody, 0o644)
	}); err == nil || !strings.Contains(err.Error(), "contains nested site source") {
		t.Fatalf("promotion accepted a nested site created during generation: %v", err)
	}
	for _, test := range []struct{ root, configPath, want string }{
		{nested, configPath, "overlaps publication"},
		{root, "", "contains nested site source"},
	} {
		if _, err := CheckPlan(test.root, cfg, test.configPath); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("check at %q: %v, want %q", test.root, err, test.want)
		}
		if err := Publish(test.root, cfg, test.configPath, func(*Plan, string) error {
			t.Fatal("generation started with overlapping site source")
			return nil
		}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("build at %q: %v, want %q", test.root, err, test.want)
		}
	}
	if _, err := os.Lstat(filepath.Join(nested, safepath.PublicationLockPath)); !os.IsNotExist(err) {
		t.Fatalf("refused inner build changed the publication: %v", err)
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != string(configBody) {
		t.Fatalf("nested source changed: %q, %v", data, err)
	}
	makeRecoveryJournal(t, target)
	previous := filepath.Join(safepath.PublicationStatePath(target), "previous")
	if err := os.Rename(target, previous); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPlan(filepath.Join(previous, "embedded"), cfg, ""); err == nil || !strings.Contains(err.Error(), "inside publication state") {
		t.Fatalf("check accepted a site in an interrupted publication: %v", err)
	}
}

func TestPublishRefusesActiveOverlapsAcrossSiteRoots(t *testing.T) {
	for _, test := range []struct{ ancestor, legacy bool }{
		{}, {ancestor: true}, {legacy: true}, {ancestor: true, legacy: true},
	} {
		root := t.TempDir()
		child := filepath.Join(root, "nested")
		outer, inner := config.DefaultSiteConfig(), config.DefaultSiteConfig()
		outer.OutputDir = filepath.Join("nested", "public")
		inner.OutputDir = filepath.Join("public", "preview")
		active := filepath.Join(child, inner.OutputDir)
		publishRoot, cfg := root, outer
		if test.ancestor {
			active = filepath.Join(root, outer.OutputDir)
			publishRoot, cfg = child, inner
		}
		path := safepath.PublicationTargetLock(active)
		if test.legacy {
			path = filepath.Join(safepath.PublicationStatePath(active), "lock")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		lock := flock.New(path)
		t.Cleanup(func() { _ = lock.Close() })
		if err := lock.Lock(); err != nil {
			t.Fatal(err)
		}
		if err := Publish(publishRoot, cfg, "", func(*Plan, string) error {
			t.Fatal("generation started with an active overlapping output")
			return nil
		}); !errors.Is(err, ErrPublicationBusy) || !strings.Contains(err.Error(), "overlaps active publication") {
			t.Fatalf("build did not recognize the active target %q: %v", active, err)
		}
	}
}

func TestPublishHonorsLegacyTargetLock(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	state := filepath.Join(root, safepath.PublicationStatePath(cfg.OutputDir))
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(state, "lock"))
	defer func() { _ = lock.Close() }()
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("generation started while the target lock was held")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "another build is publishing") {
		t.Fatalf("unexpected legacy lock error: %v", err)
	}
	for _, entry := range []string{"owner", "next", "previous"} {
		if _, err := os.Lstat(filepath.Join(state, entry)); !os.IsNotExist(err) {
			t.Fatalf("build touched %s in the locked journal: %v", entry, err)
		}
	}
}

func TestPublishRefusesOverlappingPublications(t *testing.T) {
	for _, test := range []struct {
		name, existing, target string
		interrupted            bool
	}{
		{"published ancestor", "public", "public/preview", false},
		{"published descendant", "public/preview", "public", false},
		{"interrupted ancestor", "public", "public/preview", true},
		{"interrupted descendant", "public/preview", "public", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := config.DefaultSiteConfig()
			cfg.OutputDir = test.existing
			if err := Publish(root, cfg, "", func(plan *Plan, _ string) error {
				return plan.Emit("index.html", "page", strings.NewReader("existing output"))
			}); err != nil {
				t.Fatal(err)
			}
			existing := filepath.Join(root, test.existing)
			if test.interrupted {
				makeRecoveryJournal(t, existing)
				previous := filepath.Join(safepath.PublicationStatePath(existing), "previous")
				if err := os.Rename(existing, previous); err != nil {
					t.Fatal(err)
				}
				existing = previous
			}
			cfg.OutputDir = test.target
			if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "overlaps") {
				t.Fatalf("check should refuse overlapping output: %v", err)
			}
			if err := Publish(root, cfg, "", func(*Plan, string) error {
				t.Fatal("generation started with overlapping output")
				return nil
			}); err == nil || !strings.Contains(err.Error(), "overlaps") {
				t.Fatalf("build should refuse overlapping output: %v", err)
			}
			if data, err := os.ReadFile(filepath.Join(existing, "index.html")); err != nil || string(data) != "existing output" {
				t.Fatalf("existing publication changed: %q, %v", data, err)
			}
		})
	}
}

func makeRecoveryJournal(t *testing.T, target string) {
	t.Helper()
	state := safepath.PublicationStatePath(target)
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "owner"), []byte(safepath.PublicationMarker), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertPublicationStateRemoved(t *testing.T, root, target string) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(root, safepath.PublicationLockPath),
		safepath.PublicationStatePath(target),
		safepath.PublicationTargetLock(target),
		safepath.PublicationPreviewLock(target),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("publication left %q: %v", path, err)
		}
	}
}

func TestPublishReservesSiteLockPath(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.OutputDir = filepath.Join(safepath.PublicationLockPath, "public")
	if _, err := CheckPlan(root, cfg, ""); err == nil {
		t.Fatal("check accepted an output inside the site lock path")
	}
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("handled separately"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(root, safepath.PublicationLockPath)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg.OutputDir = "public"
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("generation started with a symlinked site lock")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "must be a regular file") {
		t.Fatalf("build should refuse a symlinked site lock: %v", err)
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

func TestPublicationProtectsThemesUnderSiteRoot(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	for _, dir := range []string{child, filepath.Join(root, "generated", "parent")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(child, "config.toml"), []byte(`extends = "generated/parent"`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultSiteConfig()
	cfg.ThemesDir, cfg.Theme = ".", "child"
	for _, target := range []string{"generated", filepath.Join("child", "public")} {
		cfg.OutputDir = target
		if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "overlaps theme") {
			t.Fatalf("output %q should be rejected before publication: %v", target, err)
		}
	}
	cfg.OutputDir = "public"
	if _, err := CheckPlan(root, cfg, ""); err != nil {
		t.Fatalf("unrelated output should stay supported: %v", err)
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

func TestPublicationMarkerDoesNotClaimCopiedSource(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.ContentDir = "."
	if err := Publish(root, cfg, "", func(*Plan, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, cfg.OutputDir)
	assertPublicationStateRemoved(t, root, target)
	marker, err := os.ReadFile(filepath.Join(target, safepath.PublicationOutputMarker))
	if err != nil {
		t.Fatal(err)
	}
	cfg.OutputDir = "source"
	source := filepath.Join(root, cfg.OutputDir)
	if err := os.Mkdir(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, safepath.PublicationOutputMarker), marker, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPlan(root, cfg, ""); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
		t.Fatalf("check accepted copied ownership marker: %v", err)
	}
	if err := Publish(root, cfg, "", func(*Plan, string) error {
		t.Fatal("generation started with source as output")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "unowned nonempty output") {
		t.Fatalf("build accepted copied ownership marker: %v", err)
	}
}
