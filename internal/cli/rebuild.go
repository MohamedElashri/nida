package cli

import (
	"fmt"
	"io"

	"github.com/MohamedElashri/nida/internal/bundled"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/diagnostics"
	"github.com/MohamedElashri/nida/internal/feeds"
	"github.com/MohamedElashri/nida/internal/markdown"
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
	return publishSite(opts, cfg, path)
}

func renderBuildState(siteRoot string, cfg config.SiteConfig, path string, emit pipeline.EmitFile, cache *markdown.PageCache) (buildResult, error) {
	images := templates.NewImageOutputs(func(path, source string, body io.Reader) error {
		if err := emit(path, source, body); err != nil {
			return outputCheckError{err}
		}
		return nil
	})
	state, err := site.LoadForBuild(siteRoot, cfg, images, cache)
	if err != nil {
		return buildResult{}, err
	}
	pages, err := render.RenderSiteWithImages(siteRoot, cfg, state, images)
	if err != nil {
		return buildResult{}, layoutError{err}
	}
	if len(state.FragmentLinks) != 0 {
		htmlByRoute := make(map[string]string, len(pages))
		for _, page := range pages {
			htmlByRoute[route.EscapePath(page.URL)] = page.Content
		}
		if err := diagnostics.CheckFragments(state.FragmentLinks, htmlByRoute); err != nil {
			return buildResult{}, err
		}
	}
	return buildResult{cfg: cfg, path: path, state: state, pages: pages}, nil
}

type layoutError struct{ error }

func (e layoutError) Unwrap() error { return e.error }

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
