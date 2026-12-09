package cli

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/bundled"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/feeds"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/robots"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/searchindex"
	"github.com/MohamedElashri/nida/internal/site"
	"github.com/MohamedElashri/nida/internal/sitemap"
	"github.com/MohamedElashri/nida/internal/templates"
)

func rebuildSite(opts commandOptions, previous buildResult) (buildResult, error) {
	cfg, path, err := loadCommandConfig(opts)
	if err != nil {
		return buildResult{}, err
	}
	if cfg.OutputDir != previous.cfg.OutputDir || cfg.Server != previous.cfg.Server ||
		config.BasePath(cfg.BaseURL) != config.BasePath(previous.cfg.BaseURL) {
		return buildResult{}, fmt.Errorf("restart serve to apply changes to output_dir, server settings, or the base URL path")
	}
	return publishSite(opts.siteRoot, cfg, path)
}

func renderBuildState(siteRoot string, cfg config.SiteConfig, path string, emit pipeline.EmitFile) (buildResult, error) {
	images := templates.NewImageOutputs(emit)
	state, err := site.LoadWithImages(siteRoot, cfg, images)
	if err != nil {
		return buildResult{}, err
	}
	pages, err := render.RenderSiteWithImages(siteRoot, cfg, state, images)
	if err != nil {
		return buildResult{}, err
	}
	return buildResult{cfg: cfg, path: path, state: state, pages: pages}, nil
}

// buildArtifactList is the migration preflight inventory. The migration
// command can prepare a site before an optional Sass compiler is installed.
func buildArtifactList(cfg config.SiteConfig, index site.SiteIndex) []output.Artifact {
	artifacts := make([]output.Artifact, 0, 5)
	for _, name := range feeds.Filenames(cfg, index) {
		artifacts = append(artifacts, output.Artifact{Path: name})
	}
	if cfg.Sitemap.Enabled {
		artifacts = append(artifacts, output.Artifact{Path: cfg.Sitemap.Filename})
	}
	if cfg.Robots.Enabled {
		artifacts = append(artifacts, output.Artifact{Path: cfg.Robots.Filename})
	}
	if cfg.Search.Enabled {
		artifacts = append(artifacts, output.Artifact{Path: cfg.Search.Filename})
	}
	// Bundle files, so one named index.html cannot replace a page.
	// Bundles sharing a file name are reported when they are copied.
	seen := map[string]bool{}
	for _, page := range index.AllPages {
		dir := strings.TrimPrefix(route.Dir(page.URL), "/")
		for _, res := range page.Resources {
			name := path.Join(dir, filepath.ToSlash(res))
			if !seen[name] {
				seen[name] = true
				artifacts = append(artifacts, output.Artifact{Path: name, Name: fmt.Sprintf("bundle file %q of page %q", res, page.URL)})
			}
		}
	}
	return artifacts
}

func generatedFiles(result buildResult) ([]feeds.Output, error) {
	cfg := result.cfg
	files, err := feeds.GenerateAll(cfg, result.state.Index)
	if err != nil {
		return nil, err
	}
	sitemapOutput, err := sitemap.Generate(cfg, result.state, result.pages)
	if err != nil {
		return nil, err
	}
	searchOutput, err := searchindex.Generate(cfg, result.state)
	if err != nil {
		return nil, err
	}
	if sitemapOutput != nil {
		files = append(files, feeds.Output{Filename: sitemapOutput.Filename, Content: sitemapOutput.Content})
	}
	if robotsOutput := robots.Generate(cfg); robotsOutput != nil {
		files = append(files, feeds.Output{Filename: robotsOutput.Filename, Content: robotsOutput.Content})
	}
	if searchOutput != nil {
		files = append(files, feeds.Output{Filename: searchOutput.Filename, Content: searchOutput.Content})
	}
	libFiles, err := bundledFiles(result.pages)
	if err != nil {
		return nil, err
	}
	files = append(files, libFiles...)
	return files, nil
}

// bundledFiles returns the files of each bundled library a page links to.
func bundledFiles(pages []render.Page) ([]feeds.Output, error) {
	contents := make([]string, len(pages))
	for i, page := range pages {
		contents[i] = page.Content
	}
	var out []feeds.Output
	for _, lib := range bundled.Used(contents) {
		files, err := lib.Files()
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			out = append(out, feeds.Output{Filename: file.Path, Content: file.Content})
		}
	}
	return out, nil
}
