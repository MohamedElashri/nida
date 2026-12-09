package cli

import (
	"bytes"
	"fmt"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
)

func emitSite(siteRoot string, result buildResult, plan *output.Plan, rewrite func(pipeline.Manifest) error) error {
	for _, page := range result.pages {
		if err := plan.Page(page); err != nil {
			return err
		}
	}
	manifest, err := pipeline.EmitStatic(siteRoot, result.cfg, plan.Emit)
	if err != nil {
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
	return result.images.Emit(plan.Emit)
}

func publishSite(siteRoot string, cfg config.SiteConfig, configPath string) (buildResult, error) {
	var result buildResult
	err := output.Publish(siteRoot, cfg, configPath, func(plan *output.Plan, stage string) error {
		var err error
		result, err = renderBuildState(siteRoot, cfg, configPath)
		if err != nil {
			return err
		}
		return emitSite(siteRoot, result, plan, func(manifest pipeline.Manifest) error {
			stagedConfig := cfg
			stagedConfig.OutputDir = stage
			return pipeline.RewriteOutputFiles(siteRoot, stagedConfig, manifest)
		})
	})
	if err != nil {
		return buildResult{}, err
	}
	result.images = nil
	return result, nil
}
