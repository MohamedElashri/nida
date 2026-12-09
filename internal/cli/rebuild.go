package cli

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/assets"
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
)

func rebuildSite(opts commandOptions, previous buildResult, changedPaths []string) (buildResult, string, error) {
	mode := rebuildMode(previous.cfg, changedPaths)
	if mode == "assets-only" {
		if err := assets.SyncChanged(opts.siteRoot, previous.cfg, changedPaths); err != nil {
			return previous, mode, err
		}
		return previous, mode, nil
	}

	next, err := buildSiteState(opts)
	if err != nil {
		return buildResult{}, mode, err
	}

	if err := writeIncrementalOutputs(opts, previous, next, changedPaths, mode); err != nil {
		return buildResult{}, mode, err
	}

	return next, mode, nil
}

func buildSiteState(opts commandOptions) (buildResult, error) {
	cfg, path, err := loadCommandConfig(opts)
	if err != nil {
		return buildResult{}, err
	}

	return renderBuildState(opts.siteRoot, cfg, path)
}

func renderBuildState(siteRoot string, cfg config.SiteConfig, path string) (buildResult, error) {
	state, err := site.Load(siteRoot, cfg)
	if err != nil {
		return buildResult{}, err
	}

	pages, err := render.RenderSite(siteRoot, cfg, state)
	if err != nil {
		return buildResult{}, err
	}

	if err := output.ValidateWritePlan(siteRoot, cfg, pages, buildArtifactList(cfg, state.Index)); err != nil {
		return buildResult{}, err
	}

	return buildResult{cfg: cfg, path: path, state: state, pages: pages}, nil
}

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

func writeIncrementalOutputs(opts commandOptions, previous, next buildResult, changedPaths []string, mode string) error {
	changedPages, removedRoutes := diffRenderedPages(previous.pages, next.pages)

	switch mode {
	case "full":
		if err := output.WritePages(opts.siteRoot, next.cfg, next.pages); err != nil {
			return err
		}
	default:
		if len(changedPages) > 0 {
			if err := output.WritePages(opts.siteRoot, next.cfg, changedPages); err != nil {
				return err
			}
		}
	}
	if len(removedRoutes) > 0 {
		if err := output.RemovePages(opts.siteRoot, previous.cfg, removedRoutes); err != nil {
			return err
		}
	}

	prevArtifacts := artifactPaths(previous)
	nextArtifacts := artifactPaths(next)
	for _, oldPath := range prevArtifacts {
		if !slices.Contains(nextArtifacts, oldPath) {
			if err := output.RemoveFile(opts.siteRoot, previous.cfg, oldPath); err != nil {
				return err
			}
		}
	}

	if err := writeGenerated(opts.siteRoot, next); err != nil {
		return err
	}

	if err := assets.SyncChanged(opts.siteRoot, next.cfg, changedStaticPaths(next.cfg, changedPaths)); err != nil {
		return err
	}
	if err := assets.CopyPageBundles(opts.siteRoot, next.cfg, bundlePagesFromIndex(next.state.Index)); err != nil {
		return err
	}

	return nil
}

// writeGenerated runs the asset pipeline and writes feeds, sitemap, robots,
// and the search index for a build result.
func writeGenerated(siteRoot string, result buildResult) error {
	cfg := result.cfg
	if cfg.Pipeline.Active() {
		manifest, err := pipeline.Process(siteRoot, cfg)
		if err != nil {
			return err
		}
		if manifest != nil {
			if err := pipeline.RewriteOutputFiles(siteRoot, cfg, manifest); err != nil {
				return err
			}
		}
	}

	files, err := generatedFiles(result)
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := output.WriteFile(siteRoot, cfg, file.Filename, file.Content); err != nil {
			return err
		}
	}
	return nil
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

func rebuildMode(cfg config.SiteConfig, changedPaths []string) string {
	if cfg.Pipeline.Active() || len(changedPaths) == 0 {
		return "full"
	}
	staticPrefix := filepath.ToSlash(cfg.StaticDir) + "/"
	for _, path := range changedPaths {
		if !strings.HasPrefix(filepath.ToSlash(path), staticPrefix) {
			return "full"
		}
	}
	return "assets-only"
}

func diffRenderedPages(previous, next []render.Page) ([]render.Page, []string) {
	prevByURL := map[string]render.Page{}
	for _, page := range previous {
		prevByURL[page.URL] = page
	}

	nextByURL := map[string]render.Page{}
	changed := make([]render.Page, 0)
	for _, page := range next {
		nextByURL[page.URL] = page
		prev, ok := prevByURL[page.URL]
		if !ok || prev.Content != page.Content || prev.CanonicalURL != page.CanonicalURL || prev.TemplateName != page.TemplateName || prev.Title != page.Title {
			changed = append(changed, page)
		}
	}

	removed := make([]string, 0)
	for url := range prevByURL {
		if _, ok := nextByURL[url]; !ok {
			removed = append(removed, url)
		}
	}

	slices.SortFunc(changed, func(a, b render.Page) int { return strings.Compare(a.URL, b.URL) })
	slices.Sort(removed)
	return changed, removed
}

func artifactPaths(result buildResult) []string {
	artifacts := buildArtifactList(result.cfg, result.state.Index)
	paths := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		paths = append(paths, artifact.Path)
	}
	return paths
}

func changedStaticPaths(cfg config.SiteConfig, changedPaths []string) []string {
	if len(changedPaths) == 0 {
		return nil
	}
	prefix := filepath.ToSlash(strings.Trim(cfg.StaticDir, "/"))
	if prefix == "" {
		return nil
	}
	prefix += "/"

	out := make([]string, 0, len(changedPaths))
	for _, path := range changedPaths {
		if strings.HasPrefix(filepath.ToSlash(path), prefix) {
			out = append(out, filepath.ToSlash(path))
		}
	}
	return out
}
