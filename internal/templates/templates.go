package templates

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/frontmatter"
	"github.com/MohamedElashri/nida/internal/i18n"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

//go:embed builtin/*.html
var builtinFS embed.FS

const (
	baseTemplateFile = "base.html"
	templateExt      = ".html"
	shortcodeDir     = "shortcodes"
)

type Set struct {
	templates map[string]*template.Template
	// Data is site data from the data directory, exposed to every template
	// execution as .Data.
	Data map[string]any
}

func Load(siteRoot string, cfg config.SiteConfig) (Set, error) {
	return LoadWithImages(siteRoot, cfg, nil)
}

func LoadWithImages(siteRoot string, cfg config.SiteConfig, images *ImageOutputs) (Set, error) {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return Set{}, fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}

	// Roots are ordered from least to most specific: parent themes, the
	// selected theme, then the site. Later roots override earlier ones.
	templateRoots, err := themes.Dirs(absSiteRoot, cfg, "templates")
	if err != nil {
		return Set{}, fmt.Errorf("resolve theme templates: %w", err)
	}

	siteTemplateRoot, err := safepath.Join(absSiteRoot, cfg.TemplateDir)
	if err != nil {
		return Set{}, fmt.Errorf("resolve template dir: %w", err)
	}
	if err := safepath.EnsureNoSymlinkPath(absSiteRoot, siteTemplateRoot); err != nil {
		return Set{}, fmt.Errorf("check template dir: %w", err)
	}
	templateRoots = append(templateRoots, siteTemplateRoot)

	hasBase := false
	for _, root := range templateRoots {
		if _, err := os.Stat(filepath.Join(root, baseTemplateFile)); err == nil {
			hasBase = true
			break
		} else if !os.IsNotExist(err) {
			return Set{}, fmt.Errorf("load templates: %w", err)
		}
	}
	if !hasBase {
		return Set{}, fmt.Errorf("load templates: missing required %s", baseTemplateFile)
	}

	funcs, err := FuncMap(absSiteRoot, cfg, images)
	if err != nil {
		return Set{}, err
	}
	output, err := safepath.Join(absSiteRoot, cfg.OutputDir)
	if err != nil {
		return Set{}, fmt.Errorf("resolve output dir: %w", err)
	}
	var excluded map[string]bool
	if siteTemplateRoot == absSiteRoot {
		excluded, err = rootTemplateExclusions(absSiteRoot, cfg)
		if err != nil {
			return Set{}, err
		}
	}
	return loadFromRoots(absSiteRoot, output, templateRoots, excluded, funcs)
}

// Dedicated source directories are not site partials. Theme templates
// enter as their own layers even when the theme store is the site root.
func rootTemplateExclusions(siteRoot string, cfg config.SiteConfig) (map[string]bool, error) {
	excluded := map[string]bool{}
	for _, dir := range []string{cfg.ContentDir, cfg.StaticDir, cfg.DataDir, cfg.ThemesDir} {
		root, err := safepath.Join(siteRoot, dir)
		if err != nil {
			return nil, fmt.Errorf("resolve template exclusion %q: %w", dir, err)
		}
		if root != siteRoot {
			excluded[root] = true
		}
	}
	if safepath.CleanRelative(cfg.ThemesDir) != "." {
		return excluded, nil
	}
	chain, err := themes.Chain(siteRoot, cfg)
	if err != nil {
		return nil, err
	}
	for _, theme := range chain {
		excluded[theme.Dir] = true
	}
	return excluded, nil
}

func loadFromRoots(siteRoot, output string, roots []string, excluded map[string]bool, funcs template.FuncMap) (Set, error) {
	var shared []string
	entries := map[string]string{}

	for _, root := range roots {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		// Files within a root are parsed in path order; roots are parsed in
		// the order given so a later root's {{ define }} replaces an earlier one.
		var rootShared []string
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if root == siteRoot && path != root && (excluded[path] || safepath.IsGeneratedPublicationDir(siteRoot, output, path)) {
					return fs.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != templateExt {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return fmt.Errorf("refuse template symlink %q", path)
			}

			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)

			if strings.HasPrefix(relative, shortcodeDir+"/") {
				// Shortcode templates are loaded separately by internal/shortcodes.
				return nil
			}

			if relative == baseTemplateFile || strings.Contains(relative, "/") {
				rootShared = append(rootShared, path)
				return nil
			}

			name := strings.TrimSuffix(relative, filepath.Ext(relative))

			entries[name] = path
			return nil
		})
		if err != nil {
			return Set{}, fmt.Errorf("read template directory %q: %w", root, err)
		}
		slices.Sort(rootShared)
		shared = append(shared, rootShared...)
	}

	set := Set{templates: map[string]*template.Template{}}
	for name, entry := range entries {
		files := append(append([]string(nil), shared...), entry)
		tmpl := template.New("root").Funcs(funcs)
		// Built-in partials are parsed first so site and theme templates can
		// replace them by defining the same name.
		if _, err := tmpl.ParseFS(builtinFS, "builtin/*.html"); err != nil {
			return Set{}, fmt.Errorf("parse built-in templates: %w", err)
		}
		for _, file := range files {
			data, err := safepath.ReadFile(siteRoot, file)
			if err != nil {
				return Set{}, fmt.Errorf("read template %q: %w", file, err)
			}
			if _, err := tmpl.Parse(string(data)); err != nil {
				return Set{}, fmt.Errorf("parse template %q: %w", file, err)
			}
		}
		set.templates[name] = tmpl
	}

	return set, nil
}

func (s Set) Has(name string) bool {
	_, ok := s.templates[name]
	return ok
}

func (s Set) Execute(name string, data any) (string, error) {
	tmpl, ok := s.templates[name]
	if !ok {
		return "", fmt.Errorf("missing template %q", name)
	}

	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return "", fmt.Errorf("execute template %q: %w", name, err)
	}
	return b.String(), nil
}

func funcMapWith(siteRoot string, cfg config.SiteConfig, tr i18n.Translations, images *ImageOutputs) template.FuncMap {
	imageInfo := staticImageMetadata(siteRoot, cfg)
	return template.FuncMap{
		"t":                 tr.T,
		"formatDate":        formatDate,
		"formatDateWith":    formatDateWith,
		"safeHTML":          unsafeHTML,
		"unsafeHTML":        unsafeHTML,
		"safeCSS":           unsafeCSS,
		"unsafeCSS":         unsafeCSS,
		"join":              joinValues,
		"add":               add,
		"sub":               sub,
		"hasSuffix":         strings.HasSuffix,
		"hasPrefix":         strings.HasPrefix,
		"contains":          strings.Contains,
		"lower":             strings.ToLower,
		"trimSpace":         strings.TrimSpace,
		"replace":           strings.ReplaceAll,
		"default":           defaultString,
		"slugify":           content.DeriveSlug,
		"documentDirection": config.DocumentDirection,
		"groupByYear":       groupByYear,
		"groupByMonth":      groupByMonth,
		"now":               time.Now,
		"asset":             assetURLFunc(cfg),
		"assetURL":          assetURLFunc(cfg),
		"imageVariant":      imageVariantFunc(cfg),
		"imageSrcset":       imageSrcsetFunc(cfg, imageInfo),
		"imagePresetSrcset": imagePresetSrcsetFunc(cfg, imageInfo),
		"imagePresetSizes":  imagePresetSizesFunc(cfg),
		"readFile":          readFileFunc(siteRoot, cfg),
		"resizeImage":       resizeImageFunc(siteRoot, cfg, images),
		"sortDesc":          sortDesc,
		"dig":               digValue,
		"dict":              dict,
		"merge":             merge,
		"slice":             sliceOf,
		"seq":               seq,
		"first":             first,
		"last":              last,
		"where":             where,
		"truncate":          truncate,
		"plainify":          content.PlainText,
		"markdownify":       markdownifyFunc(cfg),
		"absURL":            absURLFunc(cfg),
		"relURL":            relURLFunc(cfg),
		"jsonify":           jsonify,
		"syntaxCSS":         syntaxCSSFunc(cfg),
		"bundledScripts":    bundledScriptsFunc(cfg),
		"upper":             strings.ToUpper,
		"title":             content.TitleCase,
		"split":             strings.Split,
		"urlize":            content.DeriveSlug,
	}
}

func add(a, b int) int {
	return a + b
}

func sub(a, b int) int {
	return a - b
}

func joinValues(value any, sep string) string {
	return strings.Join(frontmatter.StringList(value), sep)
}

func formatDate(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}

func formatDateWith(value time.Time, format string) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(strftimeToGoLayout(format))
}

func unsafeHTML(value string) template.HTML {
	return template.HTML(value)
}

func unsafeCSS(value string) template.CSS {
	return template.CSS(value)
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func strftimeToGoLayout(format string) string {
	if strings.TrimSpace(format) == "" {
		return "2006-01-02"
	}
	replacer := strings.NewReplacer(
		"%Y", "2006",
		"%m", "01",
		"%d", "02",
		"%b", "Jan",
		"%B", "January",
		"%H", "15",
		"%M", "04",
		"%S", "05",
		"%+", time.RFC3339,
	)
	return replacer.Replace(format)
}

// YearGroup holds pages grouped by a year string.
type YearGroup struct {
	Year  string
	Pages []content.Page
}

func groupByYear(pages []content.Page) []YearGroup {
	groups := make(map[string][]content.Page)
	for _, p := range pages {
		if !p.Date.IsZero() {
			year := p.Date.Format("2006")
			groups[year] = append(groups[year], p)
		}
	}

	var years []string
	for y := range groups {
		years = append(years, y)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))

	result := make([]YearGroup, 0, len(years))
	for _, y := range years {
		result = append(result, YearGroup{Year: y, Pages: groups[y]})
	}
	return result
}

// MonthGroup holds pages from one calendar month. Month is the first day of
// that month, so templates can format it with formatDateWith.
type MonthGroup struct {
	Key   string
	Month time.Time
	Pages []content.Page
}

// groupByMonth groups dated pages by month, newest month first, keeping the
// input order within each month.
func groupByMonth(pages []content.Page) []MonthGroup {
	var groups []MonthGroup
	index := map[string]int{}
	for _, p := range pages {
		if p.Date.IsZero() {
			continue
		}
		key := p.Date.Format("2006-01")
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, MonthGroup{Key: key, Month: time.Date(p.Date.Year(), p.Date.Month(), 1, 0, 0, 0, 0, p.Date.Location())})
		}
		groups[i].Pages = append(groups[i].Pages, p)
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].Key > groups[b].Key })
	return groups
}

func readFileFunc(siteRoot string, cfg config.SiteConfig) func(string) (string, error) {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		absSiteRoot = siteRoot
	}
	allowedRoots := readFileAllowedRoots(absSiteRoot, cfg)
	output, outputErr := safepath.Join(absSiteRoot, cfg.OutputDir)
	return func(path string) (string, error) {
		if containsHiddenPathSegment(path) {
			return "", fmt.Errorf("readFile refuses hidden path segment in %q", path)
		}
		fullPath, err := safepath.Join(absSiteRoot, path)
		if err != nil {
			return "", err
		}
		if !pathUnderAnyRoot(allowedRoots, fullPath) {
			return "", fmt.Errorf("readFile path %q is outside allowed content/template/static roots", path)
		}
		if outputErr != nil {
			return "", fmt.Errorf("readFile resolve output dir: %w", outputErr)
		}
		if inGeneratedOutput(absSiteRoot, output, fullPath) {
			return "", fmt.Errorf("readFile path %q is within generated publication output", path)
		}
		data, err := safepath.ReadFile(absSiteRoot, fullPath)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
}

// inGeneratedOutput checks the ancestors of a source file under the site root.
func inGeneratedOutput(siteRoot, output, file string) bool {
	for file != siteRoot {
		dir := filepath.Dir(file)
		if dir == siteRoot || dir == file {
			break
		}
		if safepath.IsGeneratedPublicationDir(siteRoot, output, dir) {
			return true
		}
		file = dir
	}
	return false
}

func readFileAllowedRoots(absSiteRoot string, cfg config.SiteConfig) []string {
	candidates := []string{
		cfg.ContentDir,
		cfg.TemplateDir,
		cfg.StaticDir,
	}
	for _, sub := range []string{"templates", "static"} {
		dirs, _ := themes.Dirs(absSiteRoot, cfg, sub)
		for _, dir := range dirs {
			if rel, err := filepath.Rel(absSiteRoot, dir); err == nil {
				candidates = append(candidates, rel)
			}
		}
	}

	roots := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		root, err := safepath.Join(absSiteRoot, candidate)
		if err != nil {
			continue
		}
		if containsHiddenPathSegment(candidate) {
			continue
		}
		roots = append(roots, root)
	}
	return roots
}

func pathUnderAnyRoot(roots []string, path string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		if !safepath.Escapes(rel) {
			return true
		}
	}
	return false
}

func containsHiddenPathSegment(path string) bool {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimSpace(path)))
	if clean == "." || clean == "" {
		return false
	}
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func sortDesc(values []string) []string {
	out := append([]string(nil), values...)
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

func digValue(values map[string]any, path string) any {
	if values == nil {
		return nil
	}
	keys := strings.Split(path, ".")
	for i, key := range keys {
		v, ok := values[key]
		if !ok {
			return nil
		}
		if i == len(keys)-1 {
			return v
		}
		values, ok = v.(map[string]any)
		if !ok {
			return nil
		}
	}
	return values
}

// FuncMap returns the site template functions, including translations, for
// other template sets such as shortcodes.
func FuncMap(siteRoot string, cfg config.SiteConfig, images *ImageOutputs) (template.FuncMap, error) {
	tr, err := i18n.Load(siteRoot, cfg)
	if err != nil {
		return nil, err
	}
	return funcMapWith(siteRoot, cfg, tr, images), nil
}
