package templates

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

// ImageOutputs collects derivatives requested by page and shortcode templates
// during one render. A build writes them through its normal output plan.
type ImageOutputs struct {
	mu       sync.Mutex
	requests map[imageRequest]string
	files    map[string][]byte
}

type imageRequest struct {
	path, format  string
	width, height int
}

func (outputs *ImageOutputs) Emit(emit pipeline.EmitFile) error {
	outputs.mu.Lock()
	defer outputs.mu.Unlock()
	paths := make([]string, 0, len(outputs.files))
	for path := range outputs.files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		if err := emit(path, "template image derivative", bytes.NewReader(outputs.files[path])); err != nil {
			return err
		}
	}
	return nil
}

func resizeImageFunc(siteRoot string, cfg config.SiteConfig, outputs *ImageOutputs) func(string, int, int, string) string {
	if outputs == nil {
		outputs = new(ImageOutputs)
	}
	absRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		absRoot = siteRoot
	}
	basePath := config.BasePath(cfg.BaseURL)
	roots := sync.OnceValue(func() []string {
		roots := []string{absRoot, filepath.Join(absRoot, cfg.StaticDir)}
		themeRoots, _ := themes.Dirs(absRoot, cfg, "static")
		for i := len(themeRoots) - 1; i >= 0; i-- {
			roots = append(roots, themeRoots[i])
		}
		return append(roots, filepath.Join(absRoot, cfg.ContentDir))
	})

	return func(src string, width, height int, format string) string {
		req := imageRequest{path: strings.TrimPrefix(src, "/"), width: width, height: height, format: format}
		if !pipeline.ValidDimensions(width, height) {
			return joinBasePath(basePath, "/"+req.path)
		}
		outputs.mu.Lock()
		defer outputs.mu.Unlock()
		rel, ok := outputs.requests[req]
		if !ok {
			rel = outputs.resize(absRoot, roots(), req, cfg.Pipeline.Images.Quality)
			if outputs.requests == nil {
				outputs.requests = make(map[imageRequest]string)
			}
			outputs.requests[req] = rel
		}
		return joinBasePath(basePath, "/"+rel)
	}
}

func (outputs *ImageOutputs) resize(root string, roots []string, req imageRequest, quality int) string {
	data := readImageSource(root, roots, req.path)
	header, sourceFormat, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !pipeline.ValidDimensions(header.Width, header.Height) {
		return req.path
	}

	ext, encoding := imageFormats(req.format, sourceFormat)
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "nida-resize-v1/%d/%d/%s/%d\x00", req.width, req.height, encoding, quality)
	_, _ = hash.Write(data)
	basename := path.Base(req.path)
	name := strings.TrimSuffix(basename, path.Ext(basename)) + "." + hex.EncodeToString(hash.Sum(nil)[:16]) + ext
	rel := path.Join("processed_images", name)
	if _, ok := outputs.files[rel]; ok {
		return rel
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return req.path
	}
	var out bytes.Buffer
	if err := pipeline.Encode(&out, pipeline.ScaleImage(src, req.width, req.height), encoding, quality); err != nil {
		return req.path
	}
	if outputs.files == nil {
		outputs.files = make(map[string][]byte)
	}
	outputs.files[rel] = out.Bytes()
	return rel
}

func readImageSource(siteRoot string, roots []string, rel string) []byte {
	for _, root := range roots {
		candidate, err := safepath.Join(root, rel)
		if err != nil {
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
