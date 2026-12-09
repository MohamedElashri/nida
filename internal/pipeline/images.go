package pipeline

import (
	"bytes"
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
	"github.com/MohamedElashri/nida/internal/parallel"
	"github.com/MohamedElashri/nida/internal/safepath"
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
	if !IsImageFile(rel) {
		return nil
	}
	file, err := safepath.OpenFile(root, src)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxImageBytes+1))
	if err != nil {
		return err
	}
	return emitImageVariants(data, rel, src, cfg, false, opts, emit)
}

type imageVariant struct {
	width int
	data  []byte
}

func emitImageVariants(data []byte, rel, source string, cfg config.SiteConfig, strict bool, opts EmitOptions, emit EmitFile) error {
	ctx := opts.ctx()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > MaxImageBytes {
		if strict {
			return fmt.Errorf("image %q exceeds maximum size of %d bytes", source, MaxImageBytes)
		}
		return nil
	}
	widths := imageTargetWidths(cfg.Pipeline.Images)
	ext := filepath.Ext(rel)
	base := strings.TrimSuffix(rel, ext)
	write := func(variant imageVariant) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := base + "." + strconv.Itoa(variant.width) + "w" + ext
		return emit(name, source+" (resized image)", bytes.NewReader(variant.data))
	}
	cache := opts.ImageCache
	var key variantKey
	if cache != nil {
		key = imageVariantKey(data, widths, cfg.Pipeline.Images.Quality)
		if cache.used != nil {
			cache.used[key] = true
		}
		if cached, ok := cache.entries[key]; ok {
			for _, variant := range cached {
				if err := write(variant); err != nil {
					return err
				}
			}
			return nil
		}
	}
	header, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ValidDimensions(header.Width, header.Height) {
		if strict {
			return fmt.Errorf("invalid image or dimensions for %q", source)
		}
		return nil
	}
	src, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "gif") {
		if strict {
			return fmt.Errorf("cannot resize image %q", source)
		}
		return nil
	}
	targets := widths[:0]
	for _, width := range widths {
		if width <= 0 || width > MaxImageDimension {
			return fmt.Errorf("invalid image target width %d", width)
		}
		if width < header.Width {
			targets = append(targets, width)
		}
	}
	if opts.PlanOnly {
		for _, width := range targets {
			if err := write(imageVariant{width: width}); err != nil {
				return err
			}
		}
		return nil
	}

	src = opaqueFastPath(src)
	keep := cache != nil && len(cache.entries) < imageCacheEntries
	var variants []imageVariant
	var size int
	resize := func(width int) (imageVariant, error) {
		if err := ctx.Err(); err != nil {
			return imageVariant{}, err
		}
		height := max(1, header.Height*width/header.Width)
		resized := scaleImage(src, width, height)
		if err := ctx.Err(); err != nil {
			return imageVariant{}, err
		}
		var out bytes.Buffer
		if err := Encode(&out, resized, format, cfg.Pipeline.Images.Quality); err != nil {
			return imageVariant{}, err
		}
		return imageVariant{width: width, data: out.Bytes()}, nil
	}
	workers := imageVariantWorkers(header.Height, targets)
	for group := range slices.Chunk(targets, workers) {
		var batch []imageVariant
		if len(group) == 1 {
			variant, err := resize(group[0])
			if err != nil {
				return err
			}
			batch = []imageVariant{variant}
		} else {
			var err error
			batch, err = parallel.Map(group, resize)
			if err != nil {
				return err
			}
		}
		for _, variant := range batch {
			if err := write(variant); err != nil {
				return err
			}
			if keep {
				size += cap(variant.data)
				if size <= imageCacheLimit-cache.bytes {
					variants = append(variants, variant)
				} else {
					keep = false
					variants = nil
				}
			}
		}
	}
	if keep {
		if cache.entries == nil {
			cache.entries = make(map[variantKey][]imageVariant)
		}
		cache.entries[key] = variants
		cache.bytes += size
		cache.dirty = true
	}
	return nil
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
