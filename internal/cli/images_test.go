package cli

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/markdown"
)

func TestBuildPublishesOnlyReferencedVariants(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	runCommand := func(command string) {
		t.Helper()
		stderr.Reset()
		if code := run(&stdout, &stderr, []string{command, root}); code != 0 {
			t.Fatal(stderr.String())
		}
	}
	runCommand("init")
	write := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	config := append(read("config.toml"), []byte(`
[pipeline]
fingerprint = true
[pipeline.images]
enabled = true
widths = [2, 3]
[pipeline.images.presets.content]
widths = [2]
`)...)
	write("config.toml", config)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 5, 6))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"static/img/card.png", "static/img/unused.png", "content/posts/bundle/chart.png"} {
		write(name, data.Bytes())
	}
	write("content/posts/bundle/index.md", []byte("+++\ntitle = \"Bundle\"\n+++\n![Chart](chart.png)\n"))
	write("templates/index.html", []byte(`{{ define "index" }}<BASE href="img/"><img src="card.png" srcset="card.3w.png 3w">{{ end }}`))
	runCommand("check")
	for _, name := range []string{"public", ".nida-build-public"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("check created %s: %v", name, err)
		}
	}

	opts := commandOptions{siteRoot: root, markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]string
	if err := json.Unmarshal(read("public/manifest.json"), &manifest); err != nil {
		t.Fatal(err)
	}
	hashed := manifest["img/card.3w.png"]
	if hashed == "" || manifest["img/card.2w.png"] != "" || manifest["img/unused.3w.png"] != "" {
		t.Fatalf("unexpected static variant set: %v", manifest)
	}
	if !strings.Contains(string(read("public/index.html")), filepath.Base(hashed)) {
		t.Fatalf("template did not use the fingerprinted variant %q", hashed)
	}
	read("public/" + hashed)
	read("public/img/unused.png")
	read("public/posts/bundle/chart.2w.png")
	if _, err := os.Stat(filepath.Join(root, "public/posts/bundle/chart.3w.png")); !os.IsNotExist(err) {
		t.Fatalf("unreferenced bundle variant exists: %v", err)
	}
	write("templates/index.html", []byte(`{{ define "index" }}<img src="/img/card.png">{{ end }}`))
	current, err := rebuildSite(opts, previous)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "public", hashed)); !os.IsNotExist(err) {
		t.Fatalf("removed image reference left a derivative in the output: %v", err)
	}
	read("public/posts/bundle/chart.2w.png")

	config = bytes.Replace(config, []byte("[pipeline.images]"), []byte("[pipeline.images]\nreferenced_only = false"), 1)
	write("config.toml", config)
	if _, err := rebuildSite(opts, current); err != nil {
		t.Fatal(err)
	}
	read("public/posts/bundle/chart.3w.png")
	read("public/" + hashed)
}
