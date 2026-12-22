package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/diagnostics"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/release"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func emitSite(siteRoot string, result buildResult, plan *output.Plan, stage string, opts pipeline.EmitOptions) error {
	if opts.Context != nil {
		if err := opts.Context.Err(); err != nil {
			return err
		}
	}
	if err := plan.AddPages(opts.Context, result.pages); err != nil {
		return err
	}
	if images := result.cfg.Pipeline.Images; images.Enabled && images.ReferencedOnly {
		paths, err := referencedImages(opts.Context, result)
		if err != nil {
			return err
		}
		opts.ReferencedImages = paths
	}
	manifest, err := pipeline.EmitStatic(siteRoot, result.cfg, plan.Emit, opts)
	deferred := errors.Is(err, pipeline.ErrSassDeferred)
	if err != nil && !deferred {
		return err
	}
	rewrite := pipeline.HTMLRewriter(result.cfg.BaseURL, manifest)
	if stage != "" {
		if err := pipeline.RewriteStagedHTML(siteRoot, stage, rewrite); err != nil {
			return err
		}
	}
	skipped := map[string]bool{}
	opts.SkipBundleVariant = func(path string) { skipped[path] = true }
	if err := assets.EmitBundles(siteRoot, result.cfg, bundlePagesFromIndex(result.state.Index), plan.Emit, opts); err != nil {
		return err
	}
	for path := range skipped {
		if publishedFileExists(plan, manifest, path) {
			delete(skipped, path)
		}
	}
	var filter skippedVariantFilter
	if len(skipped) > 0 {
		site, err := url.Parse(result.cfg.BaseURL)
		if err != nil {
			return err
		}
		filter = skippedVariantFilter{site: site, paths: skipped}
		fingerprint := rewrite
		rewrite = func(path, source string) string {
			filtered := filter.rewrite("/"+path, source, true)
			if fingerprint != nil {
				return fingerprint(path, filtered)
			}
			return filtered
		}
	}
	fingerprintArticle := pipeline.HTMLFragmentRewriter(result.cfg.BaseURL, manifest)
	if fingerprintArticle != nil || len(skipped) > 0 {
		rewriteFeedBodies(result, func(article, source string) string {
			source = filter.rewrite(article, source, false)
			if fingerprintArticle != nil {
				return fingerprintArticle(article, source)
			}
			return source
		})
	}
	if stage != "" {
		if err := plan.WritePages(opts.Context, rewrite); err != nil {
			return err
		}
	}
	files, err := generatedFiles(result)
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := plan.Emit(file.Filename, fmt.Sprintf("generated artifact %q", file.Filename), bytes.NewReader(file.Content)); err != nil {
			return err
		}
	}
	if err := checkPublishedImages(result, plan, rewrite); err != nil {
		return err
	}
	if deferred {
		return pipeline.ErrSassDeferred
	}
	return nil
}

func checkPublishedImages(result buildResult, plan *output.Plan, rewrite func(path, source string) string) error {
	if !result.cfg.Diagnostics.Enabled {
		return nil
	}
	base, err := url.Parse(result.cfg.BaseURL)
	if err != nil {
		return err
	}
	var issues []diagnostics.Issue
	for _, page := range result.pages {
		location, err := url.Parse(route.CanonicalURL(result.cfg.BaseURL, page.URL))
		if err != nil {
			return err
		}
		content := page.Content
		if rewrite != nil {
			pagePath, err := output.PagePath(page.URL)
			if err != nil {
				return err
			}
			content = rewrite(filepath.ToSlash(pagePath), content)
		}
		issues = append(issues, diagnostics.CheckImages(base, location, content, plan.HasFile, page.URL == render.NotFoundURL)...)
	}
	if len(issues) > 0 {
		return diagnostics.Error{Issues: issues}
	}
	return nil
}

func publishedFileExists(plan *output.Plan, manifest pipeline.Manifest, path string) bool {
	if plan.HasFile(path) {
		return true
	}
	fingerprinted, ok := manifest[path]
	return ok && plan.HasFile(fingerprinted)
}

func publishSite(command commandOptions, cfg config.SiteConfig, configPath string) (buildResult, error) {
	siteRoot := command.siteRoot
	opts := command.emitOptions()
	if opts.Context != nil {
		if err := opts.Context.Err(); err != nil {
			return buildResult{}, err
		}
	}
	var signer *release.Signer
	signContext := opts.Context
	if command.signKey != "" {
		if signContext == nil {
			signContext = context.Background()
		}
		var err error
		signer, err = release.OpenSigner(signContext, siteRoot, command.signKey, cfg.BaseURL, command.sourceRevision)
		if err != nil {
			return buildResult{}, fmt.Errorf("prepare signed release: %w", err)
		}
	}
	if cfg.Pipeline.Images.Enabled && opts.ImageCache == nil {
		opts.ImageCache = &pipeline.ImageVariantCache{}
	}
	var result buildResult
	err := output.PublishWithNotification(siteRoot, cfg, configPath, func(plan *output.Plan, stage string) error {
		var journal *os.Root
		if cfg.Pipeline.Images.Enabled {
			state, err := safepath.Join(siteRoot, filepath.Dir(stage))
			if err == nil {
				journal, err = safepath.OpenDirectory(siteRoot, state)
			}
			if err == nil {
				defer journal.Close()
				opts.ImageCache.StartBuild(journal)
			}
		}
		emit := func(name, source string, body io.Reader) error {
			if opts.Context != nil {
				if err := opts.Context.Err(); err != nil {
					return err
				}
			}
			return plan.Emit(name, source, body)
		}
		var err error
		result, err = renderBuildState(siteRoot, cfg, configPath, emit, command.markdownCache)
		if err != nil {
			return err
		}
		err = emitSite(siteRoot, result, plan, stage, opts)
		if err != nil {
			return err
		}
		if signer != nil {
			result.releaseID, err = plan.SignRelease(signContext, signer)
			if err != nil {
				return fmt.Errorf("stage signed release: %w", err)
			}
			result.releaseInfoURL = signer.InformationURL()
		}
		if opts.Context != nil {
			if err := opts.Context.Err(); err != nil {
				return err
			}
		}
		if journal != nil {
			_ = opts.ImageCache.Save(journal)
		}
		if opts.Context != nil {
			return opts.Context.Err()
		}
		return nil
	}, command.onPreviewPublish)
	if errors.Is(err, pipeline.ErrSassDeferred) {
		err = errSassOptIn
	}
	if err != nil {
		return buildResult{}, err
	}
	return result, nil
}

var errSassOptIn = errors.New("SCSS needs the local Sass compiler. Use --compile-sass with trusted site input")
