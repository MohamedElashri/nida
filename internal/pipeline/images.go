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
	"slices"
	"strconv"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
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
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(resized, resized.Bounds(), src, src.Bounds(), draw.Over, nil)
	return resized
}

// EncodeImage writes img to path as "jpeg", "png", or "gif".
func EncodeImage(path string, img image.Image, format string, quality int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create dir for resized: %w", err)
	}
	outFile, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create resized file: %w", err)
	}
	err = Encode(outFile, img, format, quality)
	closeErr := outFile.Close()
	if err != nil {
		return err
	}
	return closeErr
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
	return EmitBundleVariants(filepath.Dir(srcPath), srcPath, filepath.Base(srcPath), cfg, directoryEmitter(dstDir, dstDir))
}

func EmitBundleVariants(root, src, rel string, cfg config.SiteConfig, emit EmitFile) error {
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
	return emitImageVariants(data, rel, src, cfg, false, emit)
}

func emitImageVariants(data []byte, rel, source string, cfg config.SiteConfig, strict bool, emit EmitFile) error {
	if len(data) > MaxImageBytes {
		if strict {
			return fmt.Errorf("image %q exceeds maximum size of %d bytes", source, MaxImageBytes)
		}
		return nil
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
	ext := filepath.Ext(rel)
	base := strings.TrimSuffix(rel, ext)
	for _, width := range imageTargetWidths(cfg.Pipeline.Images) {
		if width <= 0 || width > MaxImageDimension {
			return fmt.Errorf("invalid image target width %d", width)
		}
		if width >= header.Width {
			continue
		}
		height := max(1, header.Height*width/header.Width)
		var out bytes.Buffer
		if err := Encode(&out, ScaleImage(src, width, height), format, cfg.Pipeline.Images.Quality); err != nil {
			return err
		}
		name := base + "." + strconv.Itoa(width) + "w" + ext
		if err := emit(name, source+" (resized image)", &out); err != nil {
			return err
		}
	}
	return nil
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
