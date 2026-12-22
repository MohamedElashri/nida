package site

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/pipeline"
)

func writePNG(t *testing.T, path string, width, height int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
}

func TestImageResolver(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "content", "posts", "trip", "map.png"), 300, 200)
	writePNG(t, filepath.Join(root, "static", "img", "hero.png"), 1000, 500)

	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/blog/"
	r := newImageResolver(root, cfg)

	info, ok := r.Image("map.png", &content.Page{IsBundle: true, BundleDir: "posts/trip"})
	if !ok || info.Width != 300 || info.Height != 200 || info.Srcset != "" {
		t.Fatalf("unexpected bundle image info %+v ok=%v", info, ok)
	}

	info, ok = r.Image("/blog/img/hero.png", nil)
	if !ok || info.Width != 1000 || info.Srcset != "" {
		t.Fatalf("expected static size without srcset while the pipeline is off, got %+v", info)
	}

	cfg.Pipeline.Images.Enabled = true
	r = newImageResolver(root, cfg)
	info, _ = r.Image("/blog/img/hero.png", nil)
	want := "/blog/img/hero.480w.png 480w, /blog/img/hero.768w.png 768w, /blog/img/hero.png 1000w"
	if info.Srcset != want || info.Sizes == "" {
		t.Fatalf("srcset = %q sizes = %q, want %q", info.Srcset, info.Sizes, want)
	}

	if _, ok := r.Image("https://cdn.example.com/x.png", nil); ok {
		t.Fatal("external images must be skipped")
	}
	if _, ok := r.Image("missing.png", &content.Page{IsBundle: true, BundleDir: "posts/trip"}); ok {
		t.Fatal("missing images must be skipped")
	}
}

func TestImageResolverBundleSrcset(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "content", "posts", "trip", "trail map.png"), 900, 300)
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/"
	cfg.Pipeline.Images.Enabled = true

	info, ok := newImageResolver(root, cfg).Image("trail%20map.png?scale=full#map", &content.Page{IsBundle: true, BundleDir: "posts/trip"})
	want := "trail%20map.480w.png 480w, trail%20map.768w.png 768w, trail%20map.png?scale=full#map 900w"
	if !ok || info.Srcset != want {
		t.Fatalf("srcset = %q, want %q", info.Srcset, want)
	}
}

func TestImageResolverSkipsVariantsThatCannotBeResized(t *testing.T) {
	root := t.TempDir()
	page := &content.Page{IsBundle: true, BundleDir: "posts/trip"}
	bundle := filepath.Join(root, "content", page.BundleDir)
	writePNG(t, filepath.Join(bundle, "wide.png"), config.MaxImageDimension+1, 1)
	large := filepath.Join(bundle, "large.png")
	writePNG(t, large, 900, 1)
	if err := os.Truncate(large, pipeline.MaxImageBytes+1); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Enabled = true
	resolver := newImageResolver(root, cfg)
	for name, width := range map[string]int{"wide.png": config.MaxImageDimension + 1, "large.png": 900} {
		info, ok := resolver.Image(name, page)
		if !ok || info.Width != width || info.Height != 1 || info.Srcset != "" || info.Sizes != "" {
			t.Errorf("%s: expected original dimensions without variants, got %+v (found: %v)", name, info, ok)
		}
	}
}

func TestImageResolverEscapedBasePath(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "static", "hero.png"), 500, 300)
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/my%20blog/"
	cfg.Pipeline.Images.Enabled = true

	info, ok := newImageResolver(root, cfg).Image("/my%20blog/hero.png", nil)
	want := "/my%20blog/hero.480w.png 480w, /my%20blog/hero.png 500w"
	if !ok || info.Srcset != want {
		t.Fatalf("srcset = %q, want %q", info.Srcset, want)
	}
}

func TestImageResolverSkipsSymlinkedDirectories(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "static", "real", "photo.png"), 30, 20)
	if err := os.Symlink(filepath.Join(root, "static", "real"), filepath.Join(root, "static", "alias")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if info, ok := newImageResolver(root, config.DefaultSiteConfig()).Image("/alias/photo.png", nil); ok {
		t.Fatalf("read image metadata through a symlink: %+v", info)
	}
}
