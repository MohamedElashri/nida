package templates

import (
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestTemplateImageEmitsOnlyOnceAndIgnoresBuildOutputs(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	write := func(name string) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(out, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("static/photo.png")
	write("public/older.png")
	stateImage := filepath.ToSlash(filepath.Join(safepath.PublicationStatePath(cfg.OutputDir), "next", "pending.png"))
	write(stateImage)

	previous := filepath.Join(root, "previous")
	previousState := safepath.PublicationStatePath(previous)
	write("previous/images/old.png")
	write(filepath.ToSlash(filepath.Join(filepath.Base(previousState), "previous", "backup.png")))
	for _, marker := range []string{
		filepath.Join(previous, safepath.PublicationOutputMarker),
		filepath.Join(previousState, "owner"),
	} {
		if err := os.WriteFile(marker, []byte(safepath.PublicationMarker), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var emissions int
	outputs := NewImageOutputs(func(path, _ string, body io.Reader) error {
		emissions++
		img, err := png.Decode(body)
		if err != nil || img.Bounds().Size() != (image.Point{X: 2, Y: 2}) {
			t.Fatalf("unexpected derivative: %v", err)
		}
		if !strings.HasPrefix(path, "processed_images/photo.") {
			t.Fatalf("unexpected derivative path: %q", path)
		}
		return nil
	})
	resize := resizeImageFunc(root, cfg, outputs)
	first, err := resize("photo.png", 2, 2, "png")
	if err != nil {
		t.Fatal(err)
	}
	second, err := resize("/photo.png", 2, 2, "png")
	if err != nil || first != second {
		t.Fatalf("repeated request got %q, want %q (%v)", second, first, err)
	}
	for _, source := range []string{
		"public/older.png", stateImage, "previous/images/old.png",
		filepath.ToSlash(filepath.Join(filepath.Base(previousState), "previous", "backup.png")),
	} {
		got, err := resize(source, 2, 2, "png")
		if err != nil || got != "/"+source {
			t.Fatalf("expected fallback for generated input %q, got %q (%v)", source, got, err)
		}
	}
	if emissions != 1 {
		t.Fatalf("expected one derivative, got %d", emissions)
	}

	cfg.Pipeline.Images.PNGCompression = config.PNGCompressionDefault
	standard := resizeImageFunc(root, cfg, nil)
	changed, err := standard("photo.png", 2, 2, "png")
	if err != nil || changed == first || !strings.HasPrefix(changed, "/processed_images/photo.") {
		t.Fatalf("new PNG compression did not change derivative URL: %q, %v", changed, err)
	}
}
