package output

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/render"
)

func TestPublishWritesPagesAndReplacesThePreviousTree(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultSiteConfig()
	publish := func(pages []render.Page) error {
		return Publish(dir, cfg, "", func(plan *Plan, _ string) error {
			if err := plan.AddPages(context.Background(), pages); err != nil {
				return err
			}
			if err := plan.Emit("rss.xml", "feed", strings.NewReader("feed")); err != nil {
				return err
			}
			return plan.WritePages(context.Background(), nil)
		})
	}
	pages := []render.Page{
		{URL: "/", Content: "home"},
		{URL: "/posts/hello/", Content: "post"},
		{URL: "/404.html", Content: "not found"},
	}
	if err := publish(pages); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, cfg.OutputDir)
	assertFile(t, filepath.Join(output, "index.html"), "home")
	assertFile(t, filepath.Join(output, "posts", "hello", "index.html"), "post")
	assertFile(t, filepath.Join(output, "404.html"), "not found")
	assertFile(t, filepath.Join(output, "rss.xml"), "feed")

	if err := publish(pages[:1]); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"posts", "404.html"} {
		if _, err := os.Stat(filepath.Join(output, path)); !os.IsNotExist(err) {
			t.Errorf("stale output %q survives: %v", path, err)
		}
	}
	assertFile(t, filepath.Join(output, "index.html"), "home")
}

func TestPublicationRejectsEscapingAndSymlinkedOutputs(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, path := range []string{"..", "linked", filepath.Join("linked", "public")} {
		cfg := config.DefaultSiteConfig()
		cfg.OutputDir = path
		if err := Publish(dir, cfg, "", func(*Plan, string) error {
			t.Fatal("started generation with invalid destination")
			return nil
		}); err == nil {
			t.Errorf("build accepted invalid destination %q", path)
		}
		if _, err := CheckPlan(dir, cfg, ""); err == nil {
			t.Errorf("check accepted invalid destination %q", path)
		}
	}
}

func TestPlanRejectsEscapingArtifactPath(t *testing.T) {
	plan := NewPlan(nil)
	if err := plan.Emit("../outside.xml", "feed", strings.NewReader("feed")); err == nil {
		t.Fatal("accepted escaping artifact path")
	}
}

func assertFile(t *testing.T, path string, want string) {
	t.Helper()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file %q: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("unexpected content for %q: want %q got %q", path, want, string(got))
	}
}

func TestPlanRejectsCaseAliasedFilesAndDirectories(t *testing.T) {
	for _, test := range [][2]string{
		{"Guide/index.html", "guide/index.html"},
		{"Guide/first.html", "guide/second.html"},
		{"Guide", "guide/index.html"},
		{"Σ/index.html", "ς/index.html"},
		{"café/index.html", "cafe\u0301/index.html"},
	} {
		plan := NewPlan(nil)
		if err := plan.Emit(test[0], "first", strings.NewReader("a")); err != nil {
			t.Fatal(err)
		}
		if err := plan.Emit(test[1], "second", strings.NewReader("b")); err == nil {
			t.Errorf("accepted case-aliased output paths %q and %q", test[0], test[1])
		}
	}
}

func TestCheckPageClaimDoesNotReserveFilesOrDirectories(t *testing.T) {
	plan := NewPlan(nil)
	if err := plan.CheckPageClaim("/future/"); err != nil {
		t.Fatal(err)
	}
	if err := plan.Emit("future", "later file", nil); err != nil {
		t.Fatalf("the probe reserved an output directory: %v", err)
	}
	if plan.HasFile("future/index.html") {
		t.Fatal("the probe reserved an output file")
	}
	if err := plan.CheckPageClaim("/future/"); err == nil {
		t.Fatal("the probe accepted a route inside a file")
	}
}

func TestPlanChecksPageConflictsBeforeParallelStaging(t *testing.T) {
	dir := t.TempDir()
	stage, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	plan := NewPlan(stage)
	err = plan.AddPages(context.Background(), []render.Page{
		{URL: "/first/", Content: "first"},
		{URL: "/First/", Content: "conflict"},
	})
	if err == nil || !strings.Contains(err.Error(), "would overwrite") {
		t.Fatalf("expected a portable path conflict: %v", err)
	}
	if err := plan.WritePages(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("invalid pages were staged: %v, %v", files, err)
	}
}
