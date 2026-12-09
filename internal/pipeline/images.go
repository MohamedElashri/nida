package pipeline

import (
	"context"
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

func opaqueFastPath(src image.Image) image.Image {
	if opaque, ok := src.(*image.NRGBA); ok && opaque.Opaque() {
		// With full alpha the layouts and pixel values are identical. Use
		// the premultiplied fast path without copying the input pixels.
		return &image.RGBA{Pix: opaque.Pix, Stride: opaque.Stride, Rect: opaque.Rect}
	}
	return src
}

func scaleImage(src image.Image, width, height int, filter draw.Interpolator) image.Image {
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	filter.Scale(resized, resized.Bounds(), src, src.Bounds(), draw.Over, nil)
	return resized
}

// ImageEncoder applies the site's resize filter and format-specific settings.
type ImageEncoder struct {
	filterName string
	filter     draw.Interpolator
	quality    int
	png        png.CompressionLevel
}

func NewImageEncoder(cfg config.ImageConfig) ImageEncoder {
	encoder := ImageEncoder{filter: draw.CatmullRom, quality: cfg.Quality}
	switch cfg.ResizeFilter {
	case config.ImageFilterBilinear:
		encoder.filterName, encoder.filter = cfg.ResizeFilter, draw.BiLinear
	case config.ImageFilterApproxBilinear:
		encoder.filterName, encoder.filter = cfg.ResizeFilter, draw.ApproxBiLinear
	}
	if cfg.PNGCompression == config.PNGCompressionFast {
		encoder.png = png.BestSpeed
	}
	return encoder
}

// CacheSuffix identifies settings that change the bytes with the same source,
// dimensions and JPEG quality. The default retains existing cache keys and URLs.
func (e ImageEncoder) CacheSuffix(format string) string {
	suffix := ""
	if e.filterName != "" {
		suffix = "/" + e.filterName
	}
	if e.png == png.BestSpeed && (format == "" || format == "png") {
		suffix += "/png_fast"
	}
	return suffix
}

func (e ImageEncoder) Resize(ctx context.Context, w io.Writer, src image.Image, width, height int, format string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resized := scaleImage(opaqueFastPath(src), width, height, e.filter)
	if err := ctx.Err(); err != nil {
		return err
	}
	switch format {
	case "jpeg":
		quality := e.quality
		if quality <= 0 || quality > 100 {
			quality = 85
		}
		return jpeg.Encode(w, resized, &jpeg.Options{Quality: quality})
	case "png":
		return (&png.Encoder{CompressionLevel: e.png}).Encode(w, resized)
	case "gif":
		return gif.Encode(w, resized, nil)
	default:
		return fmt.Errorf("unsupported image format %q", format)
	}
}

// scratchBytes accounts for one destination and, for the kernel filters,
// the four-channel float64 intermediate across the source's full height.
func (e ImageEncoder) scratchBytes(sourceWidth, sourceHeight, width int) int64 {
	if e.filterName != config.ImageFilterApproxBilinear {
		return 36 * int64(width) * int64(sourceHeight)
	}
	height := max(1, int64(sourceHeight)*int64(width)/int64(sourceWidth))
	return 4 * int64(width) * height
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

// Keep simultaneous resize allocations bounded, with room for one image
// even when its largest derivative exceeds the scratch budget.
func imageVariantWorkers(header image.Config, widths []int, encoder ImageEncoder) int {
	if len(widths) < 2 {
		return 1
	}
	const scratchBudget = 192 << 20
	perVariant := encoder.scratchBytes(header.Width, header.Height, widths[len(widths)-1])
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
