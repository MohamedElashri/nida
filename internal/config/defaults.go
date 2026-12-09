package config

import "github.com/MohamedElashri/nida/internal/bundled"

func DefaultSiteConfig() SiteConfig {
	return SiteConfig{

		Language:    "en",
		ContentDir:  "content",
		TemplateDir: "templates",
		StaticDir:   "static",
		OutputDir:   "public",
		ThemesDir:   "themes",
		DataDir:     "data",
		Paginate:    10,
		Drafts:      false,
		MinifyHTML:  false,
		SyntaxTheme: "github",
		Taxonomies:  []TaxonomyConfig{},
		Feed: FeedConfig{
			Enabled:  true,
			Filename: "feed.xml",
			Limit:    20,
		},
		RSS: FeedConfig{
			Enabled:  false,
			Filename: "rss.xml",
			Limit:    20,
		},
		Markdown: MarkdownConfig{
			DiagramWidth: 720,
			MathFont:     bundled.MathFontLatinModern,
		},
		Sitemap: SitemapConfig{
			Enabled:  true,
			Filename: "sitemap.xml",
		},
		Robots: RobotsConfig{
			Enabled:  true,
			Filename: "robots.txt",
		},
		Server: ServerConfig{
			Host:       "127.0.0.1",
			Port:       1702,
			Livereload: true,
		},
		Permalinks: PermalinkConfig{
			"tags":       "/tags/{slug}/",
			"categories": "/categories/{slug}/",
		},
		Sections: SectionConfig{
			DefaultSortBy: "date",
			PaginatePath:  "page",
		},
		Pipeline: PipelineConfig{
			Fingerprint: false,
			MinifyCSS:   false,
			MinifyJS:    false,
			Images: ImageConfig{
				ResizeFilter:   ImageFilterApproxBilinear,
				PNGCompression: PNGCompressionFast,
				ReferencedOnly: true,
				Enabled:        false,
				Widths:         []int{480, 768, 1200},
				Quality:        85,
				Presets: map[string]ImagePresetConfig{
					"thumb": {
						Widths: []int{320, 640},
						Sizes:  "(max-width: 700px) 50vw, 320px",
					},
					"content": {
						Widths: []int{480, 768, 1200},
						Sizes:  "(max-width: 760px) 100vw, 760px",
					},
					"hero": {
						Widths: []int{768, 1200, 1600},
						Sizes:  "100vw",
					},
				},
			},
			SCSS: SCSSConfig{
				Enabled:  false,
				EntryDir: "css",
			},
		},
		Search: SearchConfig{
			Enabled:  false,
			Filename: "search_index.en.js",
		},
		Diagnostics: DiagnosticsConfig{
			Enabled: false,
		},
	}
}
