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

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/markdown"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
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
	config := bytes.Replace(read("config.toml"), []byte("name = \"tags\"\n"), []byte("name = \"tags\"\nfeed = true\n"), 1)
	config = append(config, []byte(`
[rss]
enabled = true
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
	for _, name := range []string{"static/img/card.png", "static/img/unused.png", "static/img/feed.png", "content/posts/bundle/chart.png"} {
		write(name, data.Bytes())
	}
	write("content/posts/bundle/index.md", []byte("+++\ntitle = \"Bundle\"\ntags = [\"images\"]\n+++\n![Chart](chart.png)\n\n![Feed image](/img/feed.png)\n"))
	write("templates/index.html", []byte(`{{ define "index" }}<BASE href="img/"><img src="card.png" srcset="card.3w.png 3w"><img src="/img%2Fcard.png">{{ end }}`))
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
	home := string(read("public/index.html"))
	if !strings.Contains(home, filepath.Base(hashed)) {
		t.Fatalf("template did not use the fingerprinted variant %q", hashed)
	}
	if hashedOriginal := manifest["img/card.png"]; !strings.Contains(home, `src="/img%2F`+filepath.Base(hashedOriginal)+`"`) {
		t.Fatalf("template did not preserve the escaped directory of %q:\n%s", hashedOriginal, home)
	}
	read("public/" + hashed)
	read("public/img/unused.png")
	read("public/posts/bundle/chart.2w.png")
	feedVariant := manifest["img/feed.2w.png"]
	if feedVariant == "" {
		t.Fatal("expected a fingerprinted variant for the feed image")
	}
	read("public/" + feedVariant)
	for _, name := range []string{"feed.xml", "rss.xml", "tags/images/feed.xml", "tags/images/rss.xml"} {
		body := read("public/" + name)
		if !bytes.Contains(body, []byte("/"+feedVariant+" 2w")) || bytes.Contains(body, []byte("/img/feed.2w.png 2w")) {
			t.Errorf("%s did not link to the published variant %q", name, feedVariant)
		}
	}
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
	read("public/" + feedVariant)

	config = bytes.Replace(config, []byte("[pipeline.images]"), []byte("[pipeline.images]\nreferenced_only = false"), 1)
	write("config.toml", config)
	if _, err := rebuildSite(opts, current); err != nil {
		t.Fatal(err)
	}
	read("public/posts/bundle/chart.3w.png")
	read("public/" + hashed)
}

func TestCheckPublishedImagesValidatesRewrittenURLs(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/docs/"
	cfg.Diagnostics.Enabled = true
	result := buildResult{
		cfg: cfg,
		pages: []render.Page{{
			URL:     "/posts/",
			Content: `<base href="../"><img src="images/photo.svg">`,
		}},
	}
	plan := output.NewPlan(nil)
	if err := plan.Emit("images/photo.svg", "test image", nil); err != nil {
		t.Fatal(err)
	}
	if err := checkPublishedImages(result, plan, nil); err != nil {
		t.Fatal(err)
	}
	rewrite := pipeline.HTMLRewriter(cfg.BaseURL, pipeline.Manifest{"images/photo.svg": "images/missing.svg"})
	err := checkPublishedImages(result, plan, rewrite)
	if err == nil || !strings.Contains(err.Error(), `missing image asset "images/missing.svg"`) {
		t.Fatalf("expected the missing published image to be detected, got %v", err)
	}
}

func TestRebuildOmitsUnavailableBundleSrcsetCandidates(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run(&stdout, &stderr, []string{"init", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(rel string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	config := bytes.Replace(read("config.toml"), []byte("name = \"tags\"\n"), []byte("name = \"tags\"\nfeed = true\n"), 1)
	write("config.toml", append(config, []byte(`
[pipeline.images]
enabled = true
widths = [2, 3]
[pipeline.images.presets.content]
widths = [2, 3]
`)...))
	const bundle = "posts/photo/"
	write("content/"+bundle+"index.md", []byte("+++\ntitle = \"Photo\"\ntags = [\"images\"]\n+++\n![Photo](photo.png)\n\n[Direct link](photo.3w.png)\n"))
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 6, 3))); err != nil {
		t.Fatal(err)
	}
	write("static/cover.png", imageData.Bytes())
	write("templates/index.html", []byte(`{{ define "index" }}<img src="/cover.png" srcset="{{ imagePresetSrcset "content" "cover.png" }}">{{ end }}`))
	write("content/"+bundle+"photo.png", imageData.Bytes())
	opts := commandOptions{siteRoot: root, markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	read("public/" + bundle + "photo.3w.png")

	// Retain the image header and truncate its pixel data.
	headerEnd := bytes.Index(imageData.Bytes(), []byte("IDAT")) + len("IDAT")
	if headerEnd < len("IDAT") || headerEnd >= imageData.Len() {
		t.Fatal("test PNG is missing an image data chunk")
	}
	damaged := imageData.Bytes()[:headerEnd+1]
	write("content/"+bundle+"photo.png", damaged)
	write("static/"+bundle+"photo.2w.png", imageData.Bytes())
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	if code := run(&stdout, &stderr, []string{"check", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	if !bytes.Equal(read("public/"+bundle+"photo.png"), damaged) {
		t.Fatal("the undecodable original was not copied")
	}
	if !bytes.Equal(read("public/"+bundle+"photo.2w.png"), imageData.Bytes()) {
		t.Fatal("the available candidate from static was not copied")
	}
	if _, err := os.Stat(filepath.Join(root, "public", bundle, "photo.3w.png")); !os.IsNotExist(err) {
		t.Fatalf("the unavailable candidate was not removed: %v", err)
	}
	for _, rel := range []string{"public/" + bundle + "index.html", "public/feed.xml", "public/tags/images/feed.xml"} {
		markup := string(read(rel))
		if !strings.Contains(markup, "photo.2w.png 2w") || strings.Contains(markup, "photo.3w.png 3w") {
			t.Errorf("unexpected srcset in %s:\n%s", rel, markup)
		}
	}
	if html := read("public/" + bundle + "index.html"); !bytes.Contains(html, []byte(`href="photo.3w.png"`)) {
		t.Fatalf("an explicitly authored link was changed:\n%s", html)
	}
	if html := read("public/index.html"); !bytes.Contains(html, []byte(`cover.3w.png 3w`)) {
		t.Fatalf("a healthy template preset candidate was changed:\n%s", html)
	}
}
