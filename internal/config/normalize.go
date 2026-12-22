package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/safepath"
)

func normalize(cfg *SiteConfig) error {
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	cfg.Title = strings.TrimSpace(cfg.Title)
	cfg.Description = strings.TrimSpace(cfg.Description)
	cfg.Language = strings.TrimSpace(cfg.Language)
	cfg.Author = strings.TrimSpace(cfg.Author)
	cfg.ContentDir = cleanRelativePath(cfg.ContentDir)
	cfg.TemplateDir = cleanRelativePath(cfg.TemplateDir)
	cfg.StaticDir = cleanRelativePath(cfg.StaticDir)
	cfg.OutputDir = cleanRelativePath(cfg.OutputDir)
	cfg.ThemesDir = cleanRelativePath(cfg.ThemesDir)
	cfg.DataDir = cleanRelativePath(cfg.DataDir)
	cfg.Theme = strings.TrimSpace(cfg.Theme)
	cfg.SyntaxTheme = strings.TrimSpace(cfg.SyntaxTheme)
	cfg.RSS.Filename = cleanRelativePath(cfg.RSS.Filename)
	cfg.Feed.Filename = cleanRelativePath(cfg.Feed.Filename)
	cfg.RobotsMeta = strings.TrimSpace(cfg.RobotsMeta)
	cfg.EditURL = strings.TrimSpace(cfg.EditURL)
	cfg.Sitemap.Filename = cleanRelativePath(cfg.Sitemap.Filename)
	cfg.Robots.Filename = cleanRelativePath(cfg.Robots.Filename)
	cfg.Search.Filename = cleanRelativePath(cfg.Search.Filename)
	cfg.Pipeline.SCSS.EntryDir = cleanRelativePath(cfg.Pipeline.SCSS.EntryDir)
	cfg.Server.Host = strings.TrimSpace(cfg.Server.Host)
	cfg.Pipeline.Images.ResizeFilter = strings.ToLower(strings.TrimSpace(cfg.Pipeline.Images.ResizeFilter))
	cfg.Pipeline.Images.PNGCompression = strings.ToLower(strings.TrimSpace(cfg.Pipeline.Images.PNGCompression))
	if cfg.Pipeline.Images.ResizeFilter == "" {
		cfg.Pipeline.Images.ResizeFilter = ImageFilterApproxBilinear
	}
	if cfg.Pipeline.Images.PNGCompression == "" {
		cfg.Pipeline.Images.PNGCompression = PNGCompressionFast
	}
	presets := make(map[string]ImagePresetConfig, len(cfg.Pipeline.Images.Presets))
	for _, raw := range slices.Sorted(maps.Keys(cfg.Pipeline.Images.Presets)) {
		name := strings.TrimSpace(raw)
		if _, exists := presets[name]; exists {
			return fmt.Errorf("pipeline.images.presets contains duplicate name %q after trimming whitespace", name)
		}
		preset := cfg.Pipeline.Images.Presets[raw]
		preset.Sizes = strings.TrimSpace(preset.Sizes)
		presets[name] = preset
	}
	cfg.Pipeline.Images.Presets = presets

	if cfg.Sections.PaginatePath == "" {
		cfg.Sections.PaginatePath = "page"
	}
	if cfg.Sections.DefaultSortBy == "" {
		cfg.Sections.DefaultSortBy = "date"
	}

	if cfg.Taxonomies == nil {
		cfg.Taxonomies = []TaxonomyConfig{}
	}
	return nil
}

func cleanRelativePath(value string) string {
	return safepath.CleanRelative(value)
}
