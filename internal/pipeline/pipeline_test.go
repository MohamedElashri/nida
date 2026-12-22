package pipeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"golang.org/x/image/draw"
)

func TestEmitStaticCompilesThemeSCSSWithoutSiteStaticDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake sass shell script is Unix-only")
	}

	dir := t.TempDir()
	themeSCSSDir := filepath.Join(dir, "themes", "calm", "scss")
	if err := os.MkdirAll(themeSCSSDir, 0o755); err != nil {
		t.Fatalf("mkdir theme scss dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themeSCSSDir, "site.scss"), []byte("$color: #123456;\nbody { color: $color; }\n"), 0o644); err != nil {
		t.Fatalf("write theme scss: %v", err)
	}

	binDir := t.TempDir()
	sassPath := filepath.Join(binDir, "sass")
	sassScript := "#!/bin/sh\nprintf 'compiled css\\n'\n"
	if err := os.WriteFile(sassPath, []byte(sassScript), 0o755); err != nil {
		t.Fatalf("write fake sass: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := config.DefaultSiteConfig()
	cfg.StaticDir = "static"
	cfg.OutputDir = "public"
	cfg.Theme = "calm"
	cfg.Pipeline.SCSS.Enabled = true
	cfg.Pipeline.SCSS.EntryDir = "css"

	if _, err := EmitStatic(dir, cfg, testFileEmitter(filepath.Join(dir, cfg.OutputDir)), EmitOptions{}); err != nil {
		t.Fatalf("EmitStatic returned error: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "public", "css", "site.css"))
	if err != nil {
		t.Fatalf("read compiled css: %v", err)
	}
	if string(got) != "compiled css\n" {
		t.Fatalf("unexpected compiled css %q", string(got))
	}
}

func TestImageTargetWidthsIncludesPresetWidths(t *testing.T) {
	cfg := config.ImageConfig{
		Widths: []int{768, 480, 768},
		Presets: map[string]config.ImagePresetConfig{
			"hero":  {Widths: []int{1200, 768}},
			"thumb": {Widths: []int{320}},
		},
	}

	got := imageTargetWidths(cfg)
	want := []int{320, 480, 768, 1200}
	if len(got) != len(want) {
		t.Fatalf("got widths %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got widths %v, want %v", got, want)
		}
	}
}

func TestBundleImageBatchWritesSmallerWidthsOnly(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "map.png")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 900, 300))); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Enabled = true
	out := filepath.Join(dir, "out")
	batch := NewImageBatch(cfg, EmitOptions{})
	if err := batch.AddBundle(dir, src, "map.png", testFileEmitter(out)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"map.320w.png", "map.480w.png", "map.640w.png", "map.768w.png"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatalf("expected %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "map.1200w.png")); !os.IsNotExist(err) {
		t.Fatal("must not upscale beyond the original width")
	}

	notImage := filepath.Join(dir, "src", "fake.png")
	if err := os.WriteFile(notImage, []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := batch.AddBundle(dir, notImage, "fake.png", testFileEmitter(out)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Flush(); err != nil {
		t.Fatalf("undecodable files should be skipped, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "fake.320w.png")); !os.IsNotExist(err) {
		t.Fatalf("unexpected variant for undecodable file: %v", err)
	}
}

func TestEmitStaticMinifiesAndFingerprintsThemeAndSiteAssets(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"static/site.css":               "body {\n  color : red ;\n}\n/* comment */\n",
		"themes/t/static/theme.js":      "// comment\nfunction greet ( name ) {\n  return 'hi ' + name ;\n}\n",
		"themes/t/static/site.css":      "body { color: blue; }",
		"themes/t/static/vendor.min.js": "keep  this",
	}
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.DefaultSiteConfig()
	cfg.Theme = "t"
	cfg.Pipeline.MinifyCSS = true
	cfg.Pipeline.MinifyJS = true

	if _, err := EmitStatic(root, cfg, testFileEmitter(filepath.Join(root, cfg.OutputDir)), EmitOptions{}); err != nil {
		t.Fatalf("EmitStatic returned error: %v", err)
	}
	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, "public", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read("site.css"); got != "body{color:red}" {
		t.Fatalf("site CSS should win and be minified, got %q", got)
	}
	if got := read("theme.js"); strings.Contains(got, "comment") || strings.Contains(got, "\n  ") {
		t.Fatalf("theme JS should be minified, got %q", got)
	}
	if got := read("vendor.min.js"); got != "keep  this" {
		t.Fatalf(".min.js files must be left alone, got %q", got)
	}

	cfg.Pipeline.Fingerprint = true
	manifest, err := EmitStatic(root, cfg, testFileEmitter(filepath.Join(root, cfg.OutputDir)), EmitOptions{})
	if err != nil {
		t.Fatalf("EmitStatic returned error: %v", err)
	}
	fp, ok := manifest["theme.js"]
	if !ok || fp == "theme.js" {
		t.Fatalf("expected fingerprinted theme asset, manifest=%v", manifest)
	}
	if got := read(fp); strings.Contains(got, "comment") {
		t.Fatalf("fingerprinted file should hold minified bytes, got %q", got)
	}
}

func TestEmitStaticCopiesWebPWithoutResizing(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "static"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A lossless 2x2 WebP with red, green, blue, and white pixels.
	original, err := base64.StdEncoding.DecodeString("UklGRiwAAABXRUJQVlA4TB8AAAAvAUAAAB8gEEjeHzqN+RcQFPwf3fxHZA/gBgwR/Q8BAA==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "static", "photo.webp"), original, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Enabled = true
	cfg.Pipeline.Images.ReferencedOnly = false
	cfg.Pipeline.Images.Widths = []int{1}
	output := filepath.Join(root, cfg.OutputDir)
	if _, err := EmitStatic(root, cfg, testFileEmitter(output), EmitOptions{}); err != nil {
		t.Fatalf("EmitStatic returned error: %v", err)
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "photo.webp" {
		t.Fatalf("expected only the original WebP, got %v: %v", entries, err)
	}
	if got, err := os.ReadFile(filepath.Join(output, "photo.webp")); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("expected unchanged WebP bytes, got %x: %v", got, err)
	}
}

func TestEmitStaticRejectsSameLayerSassCollision(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "static", "css")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.scss", "main.sass"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.SCSS.Enabled = true
	if _, err := EmitStatic(root, cfg, nil, EmitOptions{}); err == nil || !strings.Contains(err.Error(), "same stylesheet") {
		t.Fatalf("expected a same-layer stylesheet conflict, got %v", err)
	}
}

func TestScaleImageOpaqueFastPathMatchesCatmullRom(t *testing.T) {
	src := image.NewNRGBA(image.Rect(3, 5, 14, 14))
	for y := src.Rect.Min.Y; y < src.Rect.Max.Y; y++ {
		for x := src.Rect.Min.X; x < src.Rect.Max.X; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 13), G: uint8(y * 14), B: uint8(x * y), A: 255})
		}
	}
	want := image.NewRGBA(image.Rect(0, 0, 5, 4))
	draw.CatmullRom.Scale(want, want.Bounds(), src, src.Bounds(), draw.Over, nil)
	got := scaleImage(prepareResizeSource(src), 5, 4, draw.CatmullRom).(*image.RGBA)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("opaque fast path changed the resized pixels")
	}
}

func TestPreviewImageVariantsReuseAndInvalidateEncodedBytes(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Widths = []int{2}
	cfg.Pipeline.Images.Presets = nil
	cache := &ImageVariantCache{}
	opts := EmitOptions{ImageCache: cache}
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	run := func(rel string) []byte {
		t.Helper()
		var input bytes.Buffer
		if err := png.Encode(&input, src); err != nil {
			t.Fatal(err)
		}
		var output []byte
		err := emitTestImage(input.Bytes(), rel+".png", "source", cfg, true, opts, func(name, _ string, body io.Reader) error {
			if name != rel+".2w.png" {
				t.Errorf("output name = %q", name)
			}
			data, err := io.ReadAll(body)
			output = data
			return err
		})
		if err != nil || len(output) == 0 {
			t.Fatalf("image output failed: %v", err)
		}
		return output
	}
	first := run("one")
	cachedImage := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	cachedImage.SetNRGBA(0, 0, color.NRGBA{B: 255, A: 255})
	var cached bytes.Buffer
	if err := png.Encode(&cached, cachedImage); err != nil {
		t.Fatal(err)
	}
	if len(cache.entries) != 1 {
		t.Fatalf("cached %d entries after the first image, want 1", len(cache.entries))
	}
	// Give the cached variant different bytes from a fresh resize so that
	// this assertion detects recomputation, even with a deterministic encoder.
	for _, variants := range cache.entries {
		if len(variants) != 1 {
			t.Fatalf("cached %d variants, want 1", len(variants))
		}
		variants[0].data = cached.Bytes()
	}
	if second := run("two"); !bytes.Equal(second, cached.Bytes()) || len(cache.entries) != 1 {
		t.Fatal("same image was not reused at the new output path")
	}
	src.SetNRGBA(1, 1, color.NRGBA{R: 220, A: 255})
	if next := run("one"); bytes.Equal(next, first) || bytes.Equal(next, cached.Bytes()) || len(cache.entries) != 2 {
		t.Fatal("a change to the source reused stale image bytes")
	}
	cfg.Pipeline.Images.Widths = []int{2, 5}
	if same := run("one"); len(same) == 0 || len(cache.entries) != 3 {
		t.Fatal("changed image settings reused the previous cache key")
	}
}

func TestPreviewImageVariantsStopAfterCancellation(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Widths = []int{2, 3}
	cfg.Pipeline.Images.Presets = nil
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err := emitTestImage(input.Bytes(), "example.png", "source", cfg, true, EmitOptions{Context: ctx}, func(_, _ string, _ io.Reader) error {
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("canceled build emitted %d variants, err=%v", calls, err)
	}
}

func TestPlanOnlyKeepsFingerprintedImagePaths(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Enabled = true
	cfg.Pipeline.Images.Widths = []int{2}
	cfg.Pipeline.Images.Presets = nil
	cfg.Pipeline.Fingerprint = true
	static := filepath.Join(root, cfg.StaticDir)
	if err := os.Mkdir(static, 0o755); err != nil {
		t.Fatal(err)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 5, 5))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "sample.png"), pngData.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	emit := func(_, _ string, _ io.Reader) error { return nil }
	built, err := EmitStatic(root, cfg, emit, EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := EmitStatic(root, cfg, emit, EmitOptions{PlanOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	const variant = "sample.2w.png"
	if built[variant] == "" || planned[variant] != built[variant] {
		t.Fatalf("planned fingerprint %q, want %q", planned[variant], built[variant])
	}
}

func emitTestImage(data []byte, rel, source string, cfg config.SiteConfig, strict bool, opts EmitOptions, emit EmitFile) error {
	batch := NewImageBatch(cfg, opts)
	if err := batch.add(data, rel, source, strict, opts.PlanOnly, emit); err != nil {
		return err
	}
	return batch.Flush()
}

func testFileEmitter(root string) EmitFile {
	return func(rel, _ string, body io.Reader) error {
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	}
}

func TestEmitStaticRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "target.txt")
	writeFile(t, target, "data")
	static := filepath.Join(root, "static")
	if err := os.Mkdir(static, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(static, "linked.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	emit := func(name, _ string, _ io.Reader) error {
		t.Fatalf("unexpected emission of %q", name)
		return nil
	}
	if _, err := EmitStatic(root, config.DefaultSiteConfig(), emit, EmitOptions{}); err == nil {
		t.Fatal("expected static symlink to be rejected")
	}
}
