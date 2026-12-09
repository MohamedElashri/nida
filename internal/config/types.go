package config

type SiteConfig struct {
	BaseURL     string `toml:"base_url"`
	Title       string `toml:"title"`
	Description string `toml:"description"`
	Language    string `toml:"language"`
	Author      string `toml:"author"`
	ContentDir  string `toml:"content_dir"`
	TemplateDir string `toml:"template_dir"`
	StaticDir   string `toml:"static_dir"`
	OutputDir   string `toml:"output_dir"`
	ThemesDir   string `toml:"themes_dir"`
	DataDir     string `toml:"data_dir"`
	Theme       string `toml:"theme"`
	Paginate    int    `toml:"paginate"`
	Drafts      bool   `toml:"drafts"`
	Future      bool   `toml:"future"`
	RobotsMeta  string `toml:"robots_meta"`
	// EditURL is prefixed to a page's content path to build .EditURL, for
	// example "https://github.com/user/repo/edit/main/content/".
	EditURL string `toml:"edit_url"`
	// UpdatedFromGit sets a page's updated date from its last git commit
	// when front matter does not set one.
	UpdatedFromGit bool             `toml:"updated_from_git"`
	MinifyHTML     bool             `toml:"minify_html"`
	SyntaxTheme    string           `toml:"syntax_theme"`
	Markdown       MarkdownConfig   `toml:"markdown"`
	Taxonomies     []TaxonomyConfig `toml:"taxonomies"`
	// Feed is the Atom feed. RSS is an optional second feed for readers
	// that still expect RSS 2.0.
	Feed        FeedConfig        `toml:"feed"`
	RSS         FeedConfig        `toml:"rss"`
	Home        HomeConfig        `toml:"home"`
	Sitemap     SitemapConfig     `toml:"sitemap"`
	Robots      RobotsConfig      `toml:"robots"`
	Server      ServerConfig      `toml:"server"`
	Permalinks  PermalinkConfig   `toml:"permalinks"`
	Sections    SectionConfig     `toml:"sections"`
	Pipeline    PipelineConfig    `toml:"pipeline"`
	Search      SearchConfig      `toml:"search"`
	Diagnostics DiagnosticsConfig `toml:"diagnostics"`
	Extra       map[string]any    `toml:"extra"`

	// Warnings collects non-fatal config problems, such as unknown keys or
	// deprecated tables, for the CLI to report.
	Warnings []string `toml:"-"`
}

type HomeConfig struct {
	Sections []string `toml:"sections"`
	Limit    int      `toml:"limit"`
}

type DiagnosticsConfig struct {
	Enabled bool `toml:"enabled"`
}

type SearchConfig struct {
	Enabled  bool   `toml:"enabled"`
	Filename string `toml:"filename"`
	// Sections limits the index to these root sections. Empty indexes all.
	Sections []string `toml:"sections"`
	// BodyLimit truncates each body to this many characters. 0 keeps it all.
	BodyLimit int `toml:"body_limit"`
}

type TaxonomyConfig struct {
	Name         string `toml:"name"`
	PaginateBy   int    `toml:"paginate_by"`
	PaginatePath string `toml:"paginate_path"`
	Feed         bool   `toml:"feed"`
	Render       bool   `toml:"render"`
}

type MarkdownConfig struct {
	ExternalLinksTargetBlank bool `toml:"external_links_target_blank"`
	ExternalLinksNoFollow    bool `toml:"external_links_no_follow"`
	ExternalLinksNoReferrer  bool `toml:"external_links_no_referrer"`
	// DiagramWidth is the content width, in pixels, that Mermaid diagrams are
	// laid out for. Wider diagrams wrap labels or switch to a vertical layout
	// instead of shrinking; 0 keeps their natural layout.
	DiagramWidth int `toml:"diagram_width"`
	// HardWraps renders single newlines inside a paragraph as <br>. CommonMark
	// and most generators treat them as spaces, so this is off by default.
	HardWraps bool `toml:"hard_wraps"`
	// HeadingAnchors appends a "#" self-link to every heading.
	HeadingAnchors bool `toml:"heading_anchors"`
	// Math renders $...$ and $$...$$ TeX to MathML at build time.
	Math bool `toml:"math"`
	// MathFont picks the site-wide math stylesheet: "latin-modern" ships the
	// Latin Modern Math font, "local" uses the reader's installed math
	// fonts, and "none" ships no stylesheet.
	MathFont string `toml:"math_font"`
	// UnsafeHTML allows raw HTML in Markdown; only for trusted authors.
	UnsafeHTML bool `toml:"unsafe_html"`
}

type SectionConfig struct {
	DefaultPageTemplate string `toml:"default_page_template"`
	DefaultSortBy       string `toml:"default_sort_by"`
	PaginateBy          int    `toml:"paginate_by"`
	PaginatePath        string `toml:"paginate_path"`
}

type FeedConfig struct {
	Enabled  bool     `toml:"enabled"`
	Filename string   `toml:"filename"`
	Limit    int      `toml:"limit"`
	Sections []string `toml:"sections"`
}

type SitemapConfig struct {
	Enabled  bool   `toml:"enabled"`
	Filename string `toml:"filename"`
}

type RobotsConfig struct {
	Enabled  bool   `toml:"enabled"`
	Filename string `toml:"filename"`
	Content  string `toml:"content"`
}

type ServerConfig struct {
	Host       string `toml:"host"`
	Port       int    `toml:"port"`
	Livereload bool   `toml:"livereload"`
}

type PermalinkConfig map[string]string

type PipelineConfig struct {
	Fingerprint bool        `toml:"fingerprint"`
	MinifyCSS   bool        `toml:"minify_css"`
	MinifyJS    bool        `toml:"minify_js"`
	Images      ImageConfig `toml:"images"`
	SCSS        SCSSConfig  `toml:"scss"`
}

// Active reports whether any asset pipeline step is enabled.
func (p PipelineConfig) Active() bool {
	return p.Fingerprint || p.MinifyCSS || p.MinifyJS || p.Images.Enabled || p.SCSS.Enabled
}

const (
	ImageFilterCatmullRom     = "catmull_rom"
	ImageFilterBilinear       = "bilinear"
	ImageFilterApproxBilinear = "approx_bilinear"
	PNGCompressionDefault     = "default"
	PNGCompressionFast        = "fast"
)

type ImageConfig struct {
	ResizeFilter   string                       `toml:"resize_filter"`
	PNGCompression string                       `toml:"png_compression"`
	ReferencedOnly bool                         `toml:"referenced_only"`
	Enabled        bool                         `toml:"enabled"`
	Widths         []int                        `toml:"widths"`
	Quality        int                          `toml:"quality"`
	Presets        map[string]ImagePresetConfig `toml:"presets"`
}

type ImagePresetConfig struct {
	Widths []int  `toml:"widths"`
	Sizes  string `toml:"sizes"`
}

type SCSSConfig struct {
	Enabled  bool   `toml:"enabled"`
	EntryDir string `toml:"entry_dir"`
}

type Options struct {
	SiteRoot string
	Path     string
}
