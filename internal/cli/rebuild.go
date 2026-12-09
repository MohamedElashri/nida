package cli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/bundled"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/diagnostics"
	"github.com/MohamedElashri/nida/internal/feeds"
	"github.com/MohamedElashri/nida/internal/i18n"
	"github.com/MohamedElashri/nida/internal/markdown"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/robots"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/searchindex"
	"github.com/MohamedElashri/nida/internal/shortcodes"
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

	var next buildResult
	var err error
	if mode == "partial" {
		next, err = buildIncremental(opts, previous, changedPaths)
	} else {
		next, err = buildSiteState(opts)
	}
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

func buildIncremental(opts commandOptions, previous buildResult, changedPaths []string) (buildResult, error) {
	cfg, path, err := loadCommandConfig(opts)
	if err != nil {
		return buildResult{}, err
	}

	absSiteRoot, err := filepath.Abs(opts.siteRoot)
	if err != nil {
		return buildResult{}, err
	}
	contentRoot, err := safepath.Join(absSiteRoot, cfg.ContentDir)
	if err != nil {
		return buildResult{}, err
	}
	contentPrefix := filepath.ToSlash(cfg.ContentDir + "/")

	pathLookup := site.BuildPathLookup(previous.state.Pages, previous.state.Sections, cfg)
	codes, err := shortcodes.Load(opts.siteRoot, cfg)
	if err != nil {
		return buildResult{}, err
	}
	tr, err := i18n.Load(opts.siteRoot, cfg)
	if err != nil {
		return buildResult{}, err
	}
	env := markdown.Env{Lookup: pathLookup, Shortcodes: codes, Images: site.NewImages(opts.siteRoot, cfg), Translate: tr.Lookup}

	changedByRelPath := make(map[string]content.Page)
	removedByRelPath := make(map[string]bool)

	for _, p := range changedPaths {
		normalized := filepath.ToSlash(strings.TrimSpace(p))
		if !strings.HasPrefix(normalized, contentPrefix) {
			continue
		}
		if !strings.HasSuffix(normalized, ".md") {
			continue
		}

		relPath := strings.TrimPrefix(normalized, contentPrefix)
		fullPath, err := safepath.Join(contentRoot, relPath)
		if err != nil {
			return buildResult{}, err
		}

		if err := safepath.EnsureNoSymlinkPath(absSiteRoot, fullPath); err != nil {
			return buildResult{}, err
		}
		info, statErr := os.Lstat(fullPath)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				removedByRelPath[relPath] = true
				continue
			}
			return buildResult{}, statErr
		}
		if info.IsDir() {
			continue
		}

		page, loadErr := content.LoadPage(contentRoot, fullPath, cfg)
		if loadErr != nil {
			return buildResult{}, loadErr
		}
		if cfg.UpdatedFromGit {
			single := []content.Page{page}
			content.ApplyGitDates(contentRoot, single)
			page = single[0]
		}

		pages, err := markdown.RenderPages([]content.Page{page}, cfg, env)
		if err != nil {
			return buildResult{}, err
		}
		page = pages[0]

		changedByRelPath[page.RelativePath] = page
	}

	merged := make([]content.Page, 0, len(previous.state.Pages))
	for _, prevPage := range previous.state.Pages {
		if removedByRelPath[prevPage.RelativePath] {
			continue
		}
		if updated, ok := changedByRelPath[prevPage.RelativePath]; ok {
			merged = append(merged, updated)
			delete(changedByRelPath, prevPage.RelativePath)
		} else {
			merged = append(merged, prevPage)
		}
	}
	for _, page := range changedByRelPath {
		merged = append(merged, page)
	}

	if cfg.Diagnostics.Enabled {
		nextLookup := site.BuildPathLookup(merged, previous.state.Sections, cfg)
		if err := diagnostics.Check(opts.siteRoot, cfg, merged, previous.state.Sections, nextLookup); err != nil {
			return buildResult{}, err
		}
	}

	index, sortedPages, err := site.BuildIndex(merged, previous.state.Sections, cfg)
	if err != nil {
		return buildResult{}, err
	}

	newState := site.State{Pages: sortedPages, Sections: previous.state.Sections, Index: index}

	pages, err := render.RenderSite(opts.siteRoot, cfg, newState)
	if err != nil {
		return buildResult{}, err
	}

	if err := output.ValidateWritePlan(opts.siteRoot, cfg, pages, buildArtifactList(cfg, index)); err != nil {
		return buildResult{}, err
	}

	return buildResult{cfg: cfg, path: path, state: newState, pages: pages}, nil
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
	staticPrefix := filepath.ToSlash(strings.Trim(cfg.StaticDir, "/"))
	if staticPrefix != "" {
		staticPrefix += "/"
	}
	contentPrefix := filepath.ToSlash(strings.Trim(cfg.ContentDir, "/")) + "/"
	templatePrefix := filepath.ToSlash(strings.Trim(cfg.TemplateDir, "/")) + "/"
	configName := filepath.Base(config.DefaultConfigName)

	needsFull := false
	needsPartial := false
	needsAssets := false

	for _, changedPath := range changedPaths {
		path := filepath.ToSlash(strings.TrimSpace(changedPath))
		switch {
		case path == configName || strings.HasSuffix(path, "/"+configName):
			needsFull = true
		case strings.HasPrefix(path, templatePrefix):
			needsFull = true
		case staticPrefix != "" && strings.HasPrefix(path, staticPrefix):
			// The pipeline compiles, minifies, and fingerprints static
			// files and rewrites pages to match, so only a build updates
			// them.
			if cfg.Pipeline.Active() {
				needsFull = true
			} else {
				needsAssets = true
			}
		case strings.HasPrefix(path, contentPrefix):
			if !strings.HasSuffix(path, ".md") {
				needsFull = true
			} else {
				needsPartial = true
			}
		default:
			needsFull = true
		}
	}

	if needsFull {
		return "full"
	}
	if needsPartial {
		return "partial"
	}
	if needsAssets {
		return "assets-only"
	}
	return "partial"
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
