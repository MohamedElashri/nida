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
	MaxImageDimension = config.MaxImageDimension
	MaxImagePixels    = 60_000_000
	MaxImageBytes     = 50 << 20
)

type resizeSource struct {
	image.Image
	op draw.Op
}

func prepareResizeSource(src image.Image) resizeSource {
	switch img := src.(type) {
	case *image.NRGBA:
		if img.Opaque() {
			// With full alpha the layouts and pixel values are identical.
			// Share the pixels with the premultiplied fast path.
			return resizeSource{&image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}, draw.Src}
		}
	case *image.RGBA:
		if img.Opaque() {
			return resizeSource{img, draw.Src}
		}
	}
	return resizeSource{src, draw.Over}
}

func scaleImage(src resizeSource, width, height int, filter draw.Interpolator) image.Image {
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	filter.Scale(resized, resized.Bounds(), src.Image, src.Bounds(), src.op, nil)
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
	encoder := ImageEncoder{quality: cfg.Quality, png: png.BestSpeed}
	switch cfg.ResizeFilter {
	case config.ImageFilterCatmullRom:
		encoder.filter = draw.CatmullRom
	case config.ImageFilterBilinear:
		encoder.filterName, encoder.filter = config.ImageFilterBilinear, draw.BiLinear
	default:
		encoder.filterName, encoder.filter = config.ImageFilterApproxBilinear, draw.ApproxBiLinear
	}
	if cfg.PNGCompression == config.PNGCompressionDefault {
		encoder.png = png.DefaultCompression
	}
	return encoder
}

// CacheSuffix identifies settings that change the bytes with the same source,
// dimensions and JPEG quality. Catmull-Rom with standard PNG compression
// retains the original cache keys and URLs.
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
	return e.resize(ctx, w, prepareResizeSource(src), width, height, format)
}

func (e ImageEncoder) resize(ctx context.Context, w io.Writer, src resizeSource, width, height int, format string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resized := scaleImage(src, width, height, e.filter)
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

// ImageMetadata describes the original and whether its header and file size
// qualify it for resizing. Decode failures leave the dimensions empty.
type ImageMetadata struct {
	Width, Height int
	Resizable     bool
}

func ReadImageMetadata(file *os.File) ImageMetadata {
	header, format, err := image.DecodeConfig(file)
	if err != nil {
		return ImageMetadata{}
	}
	meta := ImageMetadata{Width: header.Width, Height: header.Height}
	if IsImageFile(file.Name()) && ValidDimensions(header.Width, header.Height) && resizableImageFormat(format) {
		info, err := file.Stat()
		meta.Resizable = err == nil && info.Size() <= MaxImageBytes
	}
	return meta
}

func resizableImageFormat(format string) bool {
	return format == "jpeg" || format == "png" || format == "gif"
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
