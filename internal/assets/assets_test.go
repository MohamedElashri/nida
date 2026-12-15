package assets

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/pipeline"
)

func TestEmitBundles(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultSiteConfig()
	source := filepath.Join(dir, cfg.ContentDir, "my-bundle", "nested")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "chart.svg"), []byte("<svg></svg>"), 0o644); err != nil {
		t.Fatal(err)
	}
	pages := []BundlePage{
		{URL: "/published.html", BundleDir: "my-bundle", Resources: []string{"nested/chart.svg"}},
		{URL: "/empty/", BundleDir: "empty"},
	}
	emitted := make(map[string]string)
	emit := func(name, _ string, body io.Reader) error {
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		emitted[name] = string(data)
		return nil
	}
	if err := EmitBundles(dir, cfg, pages, emit, pipeline.EmitOptions{}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(emitted, map[string]string{"nested/chart.svg": "<svg></svg>"}) {
		t.Fatalf("unexpected bundle output: %v", emitted)
	}

	pages[0].Resources = []string{"missing.svg"}
	if err := EmitBundles(dir, cfg, pages, emit, pipeline.EmitOptions{}); !os.IsNotExist(err) {
		t.Fatalf("expected a missing resource error, got %v", err)
	}
}
