package cli

import (
	"bytes"
	"fmt"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
)

func emitSite(siteRoot string, result buildResult, plan *output.Plan) (pipeline.Manifest, error) {
	for _, page := range result.pages {
		if err := plan.Page(page); err != nil {
			return nil, err
		}
	}
	files, err := generatedFiles(result)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if err := plan.Emit(file.Filename, fmt.Sprintf("generated artifact %q", file.Filename), bytes.NewReader(file.Content)); err != nil {
			return nil, err
		}
	}
	manifest, err := pipeline.EmitStatic(siteRoot, result.cfg, plan.Emit)
	if err != nil {
		return nil, err
	}
	if err := assets.EmitBundles(siteRoot, result.cfg, bundlePagesFromIndex(result.state.Index), plan.Emit); err != nil {
		return nil, err
	}
	if err := result.images.Emit(plan.Emit); err != nil {
		return nil, err
	}
	return manifest, nil
}

func publishSite(siteRoot string, result buildResult) error {
	return output.Publish(siteRoot, result.cfg, func(plan *output.Plan, stage string) error {
		manifest, err := emitSite(siteRoot, result, plan)
		if err != nil {
			return err
		}
		cfg := result.cfg
		cfg.OutputDir = stage
		return pipeline.RewriteOutputFiles(siteRoot, cfg, manifest)
	})
}
