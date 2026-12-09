package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

type Manifest map[string]string

// EmitFile consumes a file before returning. The source describes its owner.
type EmitFile func(relativePath, source string, body io.Reader) error

// EmitOptions controls optional external compilation and reuse of image
// derivatives for a single preview session.
type EmitOptions struct {
	Context    context.Context
	DeferSass  bool
	ImageCache *ImageVariantCache
	// PlanOnly allows path-only emission when names do not depend on image bytes.
	PlanOnly bool
	// ReferencedImages limits generated variants to these output paths when set.
	ReferencedImages map[string]bool
}

func (opts EmitOptions) ctx() context.Context {
	if opts.Context != nil {
		return opts.Context
	}
	return context.Background()
}

func Process(siteRoot string, cfg config.SiteConfig) (Manifest, error) {
	if !cfg.Pipeline.Active() {
		return nil, nil
	}
	outputRoot, err := safepath.Join(siteRoot, cfg.OutputDir)
	if err != nil {
		return nil, err
	}
	return emitStatic(siteRoot, cfg, directoryEmitter(siteRoot, outputRoot), false, EmitOptions{})
}

func directoryEmitter(siteRoot, outputRoot string) EmitFile {
	return func(rel, _ string, body io.Reader) error {
		dst, err := safepath.Join(outputRoot, rel)
		if err != nil {
			return err
		}
		if err := safepath.EnsureNoSymlinkPath(siteRoot, dst); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		file, err := os.Create(dst)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, body)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
}

// EmitStatic resolves site and theme overrides and emits every output path
// without writing it directly. The same producer is used for builds and check.
func EmitStatic(siteRoot string, cfg config.SiteConfig, emit EmitFile, opts EmitOptions) (Manifest, error) {
	return emitStatic(siteRoot, cfg, emit, true, opts)
}

func emitStatic(siteRoot string, cfg config.SiteConfig, emit EmitFile, originals bool, opts EmitOptions) (Manifest, error) {
	ctx := opts.ctx()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	siteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateRelative("static directory", cfg.StaticDir, false); err != nil {
		return nil, err
	}
	staticRoot, err := safepath.Join(siteRoot, cfg.StaticDir)
	if err != nil {
		return nil, err
	}
	themeRoots, err := themes.Dirs(siteRoot, cfg, "static")
	if err != nil {
		return nil, err
	}
	roots := []string{staticRoot}
	for i := len(themeRoots) - 1; i >= 0; i-- {
		roots = append(roots, themeRoots[i])
	}
	manifest := make(Manifest)
	seen := map[string]bool{}
	var pending []pendingStylesheet
	var deferred error
	images := NewImageBatch(cfg, opts)
	if cfg.Pipeline.SCSS.Enabled {
		err := emitSCSS(ctx, siteRoot, staticRoot, cfg, opts.DeferSass, func(rel, source string, data []byte) error {
			seen[rel] = true
			if cfg.Pipeline.Fingerprint {
				if !opts.DeferSass {
					pending = append(pending, pendingStylesheet{rel: rel, source: source, data: data})
				}
				return nil
			}
			return emit(rel, source, bytes.NewReader(data))
		})
		if errors.Is(err, ErrSassDeferred) {
			deferred = err
		} else if err != nil {
			return nil, err
		}
	}
	for _, root := range roots {
		if err := safepath.EnsureNoSymlinkPath(siteRoot, root); err != nil {
			return nil, err
		}
		err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if file == root && os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("refuse static symlink %q", file)
			}
			if seen[rel] || cfg.Pipeline.SCSS.Enabled && IsSass(rel) {
				return nil
			}
			seen[rel] = true
			return emitStaticFile(siteRoot, file, rel, cfg, manifest, &pending, emit, originals, images)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := images.Flush(); err != nil {
		return nil, err
	}
	if err := emitStylesheets(pending, manifest, config.BasePath(cfg.BaseURL), emit); err != nil {
		return nil, err
	}
	if len(manifest) > 0 {
		data, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := emit("manifest.json", "asset manifest", bytes.NewReader(data)); err != nil {
			return nil, err
		}
	}
	return manifest, deferred
}

func emitStaticFile(root, file, rel string, cfg config.SiteConfig, manifest Manifest, pending *[]pendingStylesheet, emit EmitFile, originals bool, images *ImageBatch) error {
	input, err := safepath.OpenFile(root, file)
	if err != nil {
		return err
	}
	defer input.Close()
	ext := strings.ToLower(filepath.Ext(rel))
	isImage := cfg.Pipeline.Images.Enabled && IsImageFile(rel)
	fingerprint := cfg.Pipeline.Fingerprint && (isFingerprintable(rel) || ext == ".css")
	minify := cfg.Pipeline.MinifyCSS && ext == ".css" || cfg.Pipeline.MinifyJS && (ext == ".js" || ext == ".mjs")
	if !isImage && !fingerprint && !minify {
		return emit(rel, file, input)
	}
	var reader io.Reader = input
	if isImage {
		reader = io.LimitReader(input, MaxImageBytes+1)
	}
	original, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	data := minifyAsset(rel, original, cfg.Pipeline)
	if fingerprint {
		if originals {
			if err := emit(rel, file, bytes.NewReader(original)); err != nil {
				return err
			}
		}
		if ext == ".css" {
			*pending = append(*pending, pendingStylesheet{rel: rel, source: file, data: data})
			return nil
		}
		if err := emitFingerprint(rel, file, data, manifest, emit); err != nil {
			return err
		}
	} else if err := emit(rel, file, bytes.NewReader(data)); err != nil {
		return err
	}
	if !isImage {
		return nil
	}

	return images.add(original, rel, file, true, images.opts.PlanOnly && !fingerprint, func(variant, source string, body io.Reader) error {
		if !fingerprint {
			return emit(variant, source, body)
		}
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		return emitFingerprint(variant, source, data, manifest, emit)
	})
}

// IsSass reports whether a file is an SCSS or Sass source.
func IsSass(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".scss" || ext == ".sass"
}

// IsImageFile reports whether the pipeline can resize a file.
func IsImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

func isFingerprintable(name string) bool {
	switch filepath.Ext(name) {
	case ".css", ".js", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".woff", ".woff2", ".ttf", ".eot":
		return true
	}
	return false
}
