package assets

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/safepath"
)

type BundlePage struct {
	URL       string
	BundleDir string
	Resources []string
}

// EmitBundles sends bundle resources and generated variants through the same
// destination registry as pages and static files.
func EmitBundles(siteRoot string, cfg config.SiteConfig, pages []BundlePage, emit pipeline.EmitFile, opts pipeline.EmitOptions) error {
	contentRoot, err := safepath.Join(siteRoot, cfg.ContentDir)
	if err != nil {
		return err
	}
	images := pipeline.NewImageBatch(cfg, opts)
	for _, page := range pages {
		sourceDir, err := safepath.Join(contentRoot, page.BundleDir)
		if err != nil {
			return err
		}
		outputDir := strings.TrimPrefix(route.Dir(page.URL), "/")
		for _, resource := range page.Resources {
			src, err := safepath.Join(sourceDir, resource)
			if err != nil {
				return err
			}
			rel := path.Join(outputDir, filepath.ToSlash(resource))
			if err := emitBundleFile(siteRoot, src, rel, emit); err != nil {
				return err
			}
			if cfg.Pipeline.Images.Enabled {
				if err := images.AddBundle(siteRoot, src, rel, emit); err != nil {
					return err
				}
			}
		}
	}
	return images.Flush()
}

func emitBundleFile(siteRoot, src, rel string, emit pipeline.EmitFile) error {
	input, err := safepath.OpenFile(siteRoot, src)
	if err != nil {
		return err
	}
	defer input.Close()
	return emit(rel, src, input)
}
