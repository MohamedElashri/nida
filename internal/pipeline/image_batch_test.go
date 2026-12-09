package pipeline

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
)

func TestImageBatchPublishesSingleWidthSourcesInOrder(t *testing.T) {
	previous := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Widths = []int{2}
	cfg.Pipeline.Images.Presets = nil
	batch := NewImageBatch(cfg, EmitOptions{ImageCache: &ImageVariantCache{}})
	var order []string
	for i, name := range []string{"one.png", "two.png", "three.png"} {
		source := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		source.SetNRGBA(1, 1, color.NRGBA{G: uint8(i * 40), A: 255})
		var input, want bytes.Buffer
		if err := png.Encode(&input, source); err != nil {
			t.Fatal(err)
		}
		if err := NewImageEncoder(cfg.Pipeline.Images).Resize(context.Background(), &want, source, 2, 2, "png"); err != nil {
			t.Fatal(err)
		}
		err := batch.add(input.Bytes(), name, name, true, false, func(path, _ string, body io.Reader) error {
			order = append(order, path)
			got, err := io.ReadAll(body)
			if err == nil && !bytes.Equal(got, want.Bytes()) {
				t.Errorf("queued image %s differs from direct resizing", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(order) != 0 {
		t.Fatal("images should be waiting in the same batch")
	}
	if err := batch.Flush(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"one.2w.png", "two.2w.png", "three.2w.png"}) {
		t.Fatalf("variants emitted in order %v", order)
	}
}

func TestImageBatchDoesNotCacheUndecodableBundle(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Widths = []int{2}
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewRGBA(image.Rect(0, 0, 5, 6))); err != nil {
		t.Fatal(err)
	}
	// A readable PNG header followed by incomplete pixel data.
	incomplete := input.Bytes()[:45]
	cache := &ImageVariantCache{}
	opts := EmitOptions{ImageCache: cache}
	emit := func(name, _ string, _ io.Reader) error {
		t.Fatalf("unexpected derivative of incomplete image: %s", name)
		return nil
	}
	if err := emitTestImage(incomplete, "bundle.png", "bundle.png", cfg, false, opts, emit); err != nil {
		t.Fatal(err)
	}
	if len(cache.entries) != 0 {
		t.Fatal("undecodable bundle entered the cache")
	}
	err := emitTestImage(incomplete, "static.png", "static.png", cfg, true, opts, emit)
	if err == nil || !strings.Contains(err.Error(), "cannot resize image") {
		t.Fatalf("strict image validation did not reject incomplete pixel data: %v", err)
	}
}
