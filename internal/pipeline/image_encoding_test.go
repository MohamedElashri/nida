package pipeline

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
)

func TestImageEncodingSettingsAffectCacheAndPNG(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 74, 81))
	for y := range 81 {
		for x := range 74 {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 13), G: uint8(y * 7), B: uint8(x * y), A: uint8(x + y + 100)})
		}
	}
	settings := config.DefaultSiteConfig().Pipeline.Images
	settings.ResizeFilter = config.ImageFilterCatmullRom
	settings.PNGCompression = config.PNGCompressionDefault
	standard := NewImageEncoder(settings)
	settings.PNGCompression = config.PNGCompressionFast
	fastPNG := NewImageEncoder(settings)
	settings.ResizeFilter = config.ImageFilterApproxBilinear
	fastResize := NewImageEncoder(settings)

	encode := func(encoder ImageEncoder) ([]byte, image.Image) {
		t.Helper()
		var out bytes.Buffer
		if err := encoder.Resize(context.Background(), &out, src, 31, 33, "png"); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(out.Bytes()))
		if err != nil || img.Bounds() != image.Rect(0, 0, 31, 33) {
			t.Fatalf("invalid resized PNG: %v", err)
		}
		return out.Bytes(), img
	}
	standardBytes, standardImage := encode(standard)
	fastBytes, fastImage := encode(fastPNG)
	if bytes.Equal(fastBytes, standardBytes) || !reflect.DeepEqual(fastImage, standardImage) {
		t.Fatal("fast PNG should change compressed bytes while preserving pixels")
	}
	_, approx := encode(fastResize)
	if reflect.DeepEqual(approx, standardImage) {
		t.Fatal("approximate filter returned the default pixels")
	}
	key := func(encoder ImageEncoder) variantKey {
		return imageVariantKey(standardBytes, []int{31}, encoder)
	}
	if key(standard) == key(fastPNG) || key(fastPNG) == key(fastResize) || key(standard) == key(fastResize) {
		t.Fatal("different image settings shared a cache key")
	}
	if standard.CacheSuffix("jpeg") != fastPNG.CacheSuffix("jpeg") {
		t.Fatal("PNG compression changed the JPEG key")
	}
}
