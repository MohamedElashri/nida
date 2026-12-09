package pipeline

import (
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"golang.org/x/image/draw"
)

// Limits that keep image processing from exhausting memory.
const (
	MaxImageDimension = 8192
	MaxImagePixels    = 60_000_000
	MaxImageBytes     = 50 << 20
)

// ScaleImage resizes src to exactly width by height.
func ScaleImage(src image.Image, width, height int) image.Image {
	return scaleImage(opaqueFastPath(src), width, height)
}

func opaqueFastPath(src image.Image) image.Image {
	if opaque, ok := src.(*image.NRGBA); ok && opaque.Opaque() {
		// With full alpha the layouts and pixel values are identical. Use
		// the premultiplied fast path without copying the input pixels.
		return &image.RGBA{Pix: opaque.Pix, Stride: opaque.Stride, Rect: opaque.Rect}
	}
	return src
}

func scaleImage(src image.Image, width, height int) image.Image {
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(resized, resized.Bounds(), src, src.Bounds(), draw.Over, nil)
	return resized
}

// Encode writes img as JPEG, PNG, or GIF.
func Encode(w io.Writer, img image.Image, format string, quality int) error {
	if quality <= 0 || quality > 100 {
		quality = 85
	}
	switch format {
	case "jpeg":
		return jpeg.Encode(w, img, &jpeg.Options{Quality: quality})
	case "png":
		return png.Encode(w, img)
	case "gif":
		return gif.Encode(w, img, nil)
	default:
		return fmt.Errorf("unsupported image format %q", format)
	}
}

// ResizeVariants writes name.<width>w.ext variants of a bundle image into
// dstDir for each configured width smaller than the original.
func ResizeVariants(srcPath, dstDir string, cfg config.SiteConfig) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	return EmitBundleVariants(filepath.Dir(srcPath), srcPath, filepath.Base(srcPath), cfg, directoryEmitter(dstDir, dstDir), EmitOptions{})
}

func EmitBundleVariants(root, src, rel string, cfg config.SiteConfig, emit EmitFile, opts EmitOptions) error {
	batch := NewImageBatch(cfg, opts)
	if err := batch.AddBundle(root, src, rel, emit); err != nil {
		return err
	}
	return batch.Flush()
}

type imageVariant struct {
	width int
	data  []byte
}

// Catmull-Rom uses one four-channel float64 intermediate per source
// row and destination column. Bound overlapping resize allocations, and
// always leave room to process one image at a time.
func imageVariantWorkers(sourceHeight int, widths []int) int {
	if len(widths) < 2 {
		return 1
	}
	const scratchBudget = 192 << 20
	// A derivative cannot be taller than its source. Its RGBA destination
	// therefore adds at most another four bytes to each intermediate.
	perVariant := int64(widths[len(widths)-1]) * int64(sourceHeight) * 36
	return max(1, min(runtime.GOMAXPROCS(0), 4, int(scratchBudget/perVariant)))
}

func ValidDimensions(width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	if width > MaxImageDimension || height > MaxImageDimension {
		return false
	}
	return width <= MaxImagePixels/height
}

func variantName(rel string, width int) string {
	ext := filepath.Ext(rel)
	return strings.TrimSuffix(rel, ext) + "." + strconv.Itoa(width) + "w" + ext
}

func imageTargetWidths(cfg config.ImageConfig) []int {
	seen := map[int]bool{}
	widths := make([]int, 0, len(cfg.Widths))
	for _, width := range cfg.Widths {
		if seen[width] {
			continue
		}
		seen[width] = true
		widths = append(widths, width)
	}
	for _, preset := range cfg.Presets {
		for _, width := range preset.Widths {
			if seen[width] {
				continue
			}
			seen[width] = true
			widths = append(widths, width)
		}
	}
	slices.Sort(widths)
	return widths
}
