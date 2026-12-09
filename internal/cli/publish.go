package cli

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/diagnostics"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/route"
)

func emitSite(siteRoot string, result buildResult, plan *output.Plan, rewrite func(pipeline.Manifest) error, deferSass bool) error {
	for _, page := range result.pages {
		if err := plan.Page(page); err != nil {
			return err
		}
	}
	manifest, err := pipeline.EmitStatic(siteRoot, result.cfg, plan.Emit, deferSass)
	deferred := errors.Is(err, pipeline.ErrSassDeferred)
	if err != nil && !deferred {
		return err
	}
	if rewrite != nil {
		if err := rewrite(manifest); err != nil {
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
	if err := assets.EmitBundles(siteRoot, result.cfg, bundlePagesFromIndex(result.state.Index), plan.Emit); err != nil {
		return err
	}
	if err := checkPublishedImages(result, plan); err != nil {
		return err
	}
	if deferred {
		return pipeline.ErrSassDeferred
	}
	return nil
}

func checkPublishedImages(result buildResult, plan *output.Plan) error {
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
		issues = append(issues, diagnostics.CheckImages(base, location, page.Content, plan.HasFile, page.URL == render.NotFoundURL)...)
	}
	if len(issues) > 0 {
		return diagnostics.Error{Issues: issues}
	}
	return nil
}

func publishSite(siteRoot string, cfg config.SiteConfig, configPath string, compileSass bool) (buildResult, error) {
	var result buildResult
	err := output.Publish(siteRoot, cfg, configPath, func(plan *output.Plan, stage string) error {
		var err error
		result, err = renderBuildState(siteRoot, cfg, configPath, plan.Emit)
		if err != nil {
			return err
		}
		return emitSite(siteRoot, result, plan, func(manifest pipeline.Manifest) error {
			stagedConfig := cfg
			stagedConfig.OutputDir = stage
			return pipeline.RewriteOutputFiles(siteRoot, stagedConfig, manifest)
		}, !compileSass)
	})
	if errors.Is(err, pipeline.ErrSassDeferred) {
		err = errSassOptIn
	}
	if err != nil {
		return buildResult{}, err
	}
	return result, nil
}

var errSassOptIn = errors.New("SCSS needs the local Sass compiler. Use --compile-sass with trusted site input")
