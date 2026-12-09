package templates

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

// ImageOutputs publishes unique template derivatives through the output
// plan during rendering. It retains names without retaining encoded images.
type ImageOutputs struct {
	mu       sync.Mutex
	requests map[imageRequest]string
	emitted  map[string]bool
	emit     pipeline.EmitFile
}

type imageRequest struct {
	path, format  string
	width, height int
}

func NewImageOutputs(emit pipeline.EmitFile) *ImageOutputs {
	return &ImageOutputs{emit: emit, requests: make(map[imageRequest]string), emitted: make(map[string]bool)}
}

func resizeImageFunc(siteRoot string, cfg config.SiteConfig, outputs *ImageOutputs) func(string, int, int, string) (string, error) {
	if outputs == nil {
		outputs = NewImageOutputs(nil)
	}
	absRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		absRoot = siteRoot
	}
	basePath := config.BasePath(cfg.BaseURL)
	outputDir := filepath.Join(absRoot, cfg.OutputDir)
	publicationDir := safepath.PublicationStatePath(outputDir)
	roots := sync.OnceValue(func() []string {
		roots := []string{absRoot, filepath.Join(absRoot, cfg.StaticDir)}
		themeRoots, _ := themes.Dirs(absRoot, cfg, "static")
		for i := len(themeRoots) - 1; i >= 0; i-- {
			roots = append(roots, themeRoots[i])
		}
		return append(roots, filepath.Join(absRoot, cfg.ContentDir))
	})

	return func(src string, width, height int, format string) (string, error) {
		req := imageRequest{path: strings.TrimPrefix(src, "/"), width: width, height: height, format: format}
		if !pipeline.ValidDimensions(width, height) {
			return joinBasePath(basePath, "/"+req.path), nil
		}
		outputs.mu.Lock()
		defer outputs.mu.Unlock()
		rel, ok := outputs.requests[req]
		if !ok {
			var err error
			rel, err = outputs.resize(absRoot, roots(), outputDir, publicationDir, req, cfg.Pipeline.Images)
			if err != nil {
				return "", err
			}
			outputs.requests[req] = rel
		}
		return joinBasePath(basePath, "/"+rel), nil
	}
}

func (outputs *ImageOutputs) resize(root string, roots []string, outputDir, publicationDir string, req imageRequest, cfg config.ImageConfig) (string, error) {
	data := readImageSource(root, roots, outputDir, publicationDir, req.path)
	header, sourceFormat, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !pipeline.ValidDimensions(header.Width, header.Height) {
		return req.path, nil
	}

	ext, encoding := imageFormats(req.format, sourceFormat)
	encoder := pipeline.NewImageEncoder(cfg)
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "nida-resize-v1/%d/%d/%s/%d%s\x00", req.width, req.height, encoding, cfg.Quality, encoder.CacheSuffix(encoding))
	_, _ = hash.Write(data)
	basename := path.Base(req.path)
	name := strings.TrimSuffix(basename, path.Ext(basename)) + "." + hex.EncodeToString(hash.Sum(nil)[:16]) + ext
	rel := path.Join("processed_images", name)
	if outputs.emitted[rel] {
		return rel, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return req.path, nil
	}
	if outputs.emit != nil {
		var out bytes.Buffer
		if err := encoder.Resize(context.Background(), &out, src, req.width, req.height, encoding); err != nil {
			return "", fmt.Errorf("resize image %q: %w", req.path, err)
		}
		if err := outputs.emit(rel, fmt.Sprintf("template image derivative from %q", req.path), &out); err != nil {
			return "", err
		}
	}
	outputs.emitted[rel] = true
	return rel, nil
}

func readImageSource(siteRoot string, roots []string, outputDir, publicationDir, rel string) []byte {
	for _, root := range roots {
		candidate, err := safepath.Join(root, rel)
		if err != nil || withinImageRoot(outputDir, candidate) || withinImageRoot(publicationDir, candidate) {
			continue
		}
		file, err := safepath.OpenFile(siteRoot, candidate)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(file, pipeline.MaxImageBytes+1))
		_ = file.Close()
		if err == nil && len(data) <= pipeline.MaxImageBytes {
			return data
		}
		return nil
	}
	return nil
}

func withinImageRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && !safepath.Escapes(rel)
}

func imageFormats(requested, source string) (extension, encoding string) {
	format := strings.ToLower(strings.TrimPrefix(requested, "."))
	if format == "" {
		format = source
	}
	switch format {
	case "png", "gif":
		return "." + format, format
	case "jpeg":
		if requested != "" {
			return ".jpeg", "jpeg"
		}
	}
	return ".jpg", "jpeg"
}
