package config

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/bundled"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func Validate(cfg SiteConfig) error {
	var problems []string

	if strings.TrimSpace(cfg.BaseURL) == "" {
		problems = append(problems, "base_url is required")
	} else {
		parsed, err := url.Parse(cfg.BaseURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			problems = append(problems, "base_url must be an absolute URL")
		} else if parsed.Scheme != "http" && parsed.Scheme != "https" {
			problems = append(problems, "base_url scheme must be http or https")
		}
	}

	if strings.TrimSpace(cfg.Title) == "" {
		problems = append(problems, "title is required")
	}

	if cfg.Paginate <= 0 {
		problems = append(problems, "paginate must be greater than 0")
	}

	switch cfg.Markdown.MathFont {
	case bundled.MathFontLatinModern, bundled.MathFontLocal, bundled.MathFontNone:
	default:
		problems = append(problems, `markdown.math_font must be "latin-modern", "local", or "none"`)
	}
	if cfg.Markdown.DiagramWidth < 0 {
		problems = append(problems, "markdown.diagram_width must not be negative")
	}

	if cfg.RSS.Enabled && cfg.RSS.Limit <= 0 {
		problems = append(problems, "rss.limit must be greater than 0 when rss is enabled")
	}
	if cfg.Feed.Enabled && cfg.Feed.Limit <= 0 {
		problems = append(problems, "feed.limit must be greater than 0 when feed is enabled")
	}
	if cfg.RSS.Enabled && cfg.Feed.Enabled && cfg.RSS.Filename == cfg.Feed.Filename {
		problems = append(problems, "rss.filename and feed.filename must differ")
	}
	if cfg.Search.BodyLimit < 0 {
		problems = append(problems, "search.body_limit must not be negative")
	}
	if cfg.Home.Limit < 0 {
		problems = append(problems, "home.limit must not be negative")
	}

	if cfg.Server.Port <= 0 || cfg.Server.Port > 65535 {
		problems = append(problems, "server.port must be between 1 and 65535")
	}

	seenTaxonomyNames := map[string]bool{}
	for _, t := range cfg.Taxonomies {
		if strings.TrimSpace(t.Name) == "" {
			problems = append(problems, "each taxonomy must have a name")
		} else {
			lowered := strings.ToLower(strings.TrimSpace(t.Name))
			if seenTaxonomyNames[lowered] {
				problems = append(problems, "duplicate taxonomy name: "+t.Name)
			}
			seenTaxonomyNames[lowered] = true
		}
	}

	requiredPaths := map[string]string{
		"content_dir":      cfg.ContentDir,
		"template_dir":     cfg.TemplateDir,
		"static_dir":       cfg.StaticDir,
		"output_dir":       cfg.OutputDir,
		"themes_dir":       cfg.ThemesDir,
		"data_dir":         cfg.DataDir,
		"rss.filename":     cfg.RSS.Filename,
		"feed.filename":    cfg.Feed.Filename,
		"sitemap.filename": cfg.Sitemap.Filename,
		"robots.filename":  cfg.Robots.Filename,
		"search.filename":  cfg.Search.Filename,
	}

	for field, value := range requiredPaths {
		allowDot := field != "output_dir" && field != "static_dir" && !strings.Contains(field, ".filename")
		if err := safepath.ValidateRelative(field, value, allowDot); err != nil {
			problems = append(problems, err.Error())
		}
	}
	problems = append(problems, outputOverlaps(cfg)...)
	if strings.TrimSpace(cfg.Theme) != "" {
		if err := safepath.ValidateRelative("theme", cfg.Theme, false); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if cfg.Pipeline.SCSS.Enabled {
		if err := safepath.ValidateRelative("pipeline.scss.entry_dir", cfg.Pipeline.SCSS.EntryDir, false); err != nil {
			problems = append(problems, err.Error())
		}
	}
	switch cfg.Pipeline.Images.ResizeFilter {
	case "", ImageFilterCatmullRom, ImageFilterBilinear, ImageFilterApproxBilinear:
	default:
		problems = append(problems, "pipeline.images.resize_filter must be catmull_rom, bilinear, or approx_bilinear")
	}
	switch cfg.Pipeline.Images.PNGCompression {
	case "", PNGCompressionDefault, PNGCompressionFast:
	default:
		problems = append(problems, "pipeline.images.png_compression must be default or fast")
	}
	if cfg.Pipeline.Images.Enabled {
		if !validImageWidths(cfg.Pipeline.Images.Widths) {
			problems = append(problems, fmt.Sprintf("pipeline.images.widths values must be between 1 and %d", MaxImageDimension))
		}
		for _, name := range slices.Sorted(maps.Keys(cfg.Pipeline.Images.Presets)) {
			if strings.TrimSpace(name) == "" {
				problems = append(problems, "pipeline.images.presets names must not be empty")
				continue
			}
			if !validImageWidths(cfg.Pipeline.Images.Presets[name].Widths) {
				problems = append(problems, fmt.Sprintf("pipeline.images.presets.%s.widths values must be between 1 and %d", name, MaxImageDimension))
			}
		}
	}

	if len(problems) == 0 {
		return nil
	}

	return errors.New(strings.Join(problems, "; "))
}

func validImageWidths(widths []int) bool {
	return !slices.ContainsFunc(widths, func(width int) bool { return width < 1 || width > MaxImageDimension })
}

// outputOverlaps reports source directories that output_dir would delete.
// A build replaces output_dir, so it must not be, hold, or sit
// inside a directory the site is built from, or the Git repository.
func outputOverlaps(cfg SiteConfig) []string {
	output := cleanSlash(cfg.OutputDir)
	if output == "" || output == "." {
		return nil
	}

	var problems []string
	for _, source := range protectedInputs(cfg) {
		dir := cleanSlash(source.dir)
		if dir == "" || dir == "." {
			continue
		}
		if output == dir || within(output, dir) || within(dir, output) {
			problems = append(problems, "output_dir "+cfg.OutputDir+" overlaps "+source.field+" "+source.dir+": a build replaces the output directory")
		}
	}
	return problems
}

func protectedInputs(cfg SiteConfig) []struct{ field, dir string } {
	return []struct{ field, dir string }{
		{"content_dir", cfg.ContentDir},
		{"template_dir", cfg.TemplateDir},
		{"static_dir", cfg.StaticDir},
		{"themes_dir", cfg.ThemesDir},
		{"data_dir", cfg.DataDir},
		{"translations", "i18n"},
		{"archetypes", "archetypes"},
		{"the Git repository", ".git"},
	}
}

func cleanSlash(dir string) string {
	return filepath.ToSlash(safepath.CleanRelative(dir))
}

// within reports whether path is inside dir.
func within(path, dir string) bool {
	return strings.HasPrefix(path, dir+"/")
}

// ValidateOutputConfig protects the selected config and detects filesystem
// aliases of source directories, including on case-insensitive volumes.
func ValidateOutputConfig(siteRoot string, cfg SiteConfig, configPath string) error {
	output, err := safepath.Join(siteRoot, cfg.OutputDir)
	if err != nil {
		return err
	}
	outputInfo, _ := os.Stat(output)
	for _, source := range protectedInputs(cfg) {
		if dir := cleanSlash(source.dir); dir == "" || dir == "." {
			continue
		}
		input, err := safepath.Join(siteRoot, source.dir)
		if err != nil {
			return err
		}
		inputInfo, _ := os.Stat(input)
		if pathContainsIdentity(output, inputInfo) || pathContainsIdentity(input, outputInfo) {
			return fmt.Errorf("output_dir %q overlaps %s %q on disk", cfg.OutputDir, source.field, source.dir)
		}
	}
	rel, err := filepath.Rel(output, configPath)
	if err == nil && !safepath.Escapes(rel) {
		return fmt.Errorf("output_dir %q contains the selected config %q", cfg.OutputDir, configPath)
	}
	if pathContainsIdentity(configPath, outputInfo) {
		return fmt.Errorf("output_dir %q contains the selected config %q on disk", cfg.OutputDir, configPath)
	}
	actualConfig, err := filepath.EvalSymlinks(configPath)
	if err != nil {
		return fmt.Errorf("resolve selected config: %w", err)
	}
	if pathContainsIdentity(actualConfig, outputInfo) {
		return fmt.Errorf("output_dir %q contains the selected config %q on disk", cfg.OutputDir, configPath)
	}
	return nil
}

// Match existing ancestors by identity, not spelling. A missing leaf can
// still be inside an input directory reached through an alternate path.
func pathContainsIdentity(path string, target os.FileInfo) bool {
	if target == nil {
		return false
	}
	for {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, target) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}
