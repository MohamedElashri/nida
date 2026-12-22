package content

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/frontmatter"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

func Discover(siteRoot string, cfg config.SiteConfig) ([]Page, []Section, error) {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}

	contentRoot, err := safepath.Join(absSiteRoot, cfg.ContentDir)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve content dir %q: %w", cfg.ContentDir, err)
	}
	if err := safepath.EnsureNoSymlinkPath(absSiteRoot, contentRoot); err != nil {
		return nil, nil, fmt.Errorf("check content dir %q: %w", cfg.ContentDir, err)
	}
	outputRoot, err := safepath.Join(absSiteRoot, cfg.OutputDir)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve output dir %q: %w", cfg.OutputDir, err)
	}
	return discoverAll(absSiteRoot, contentRoot, cfg, outputRoot)
}

func discoverAll(siteRoot, contentRoot string, cfg config.SiteConfig, outputRoot string) ([]Page, []Section, error) {
	type fileEntry struct {
		path     string
		isIndex  bool
		isBundle bool
	}

	var potentialPages []fileEntry
	bundleDirs := map[string]bool{}
	stagingRoot := safepath.PublicationStatePath(outputRoot)
	scanPublicationState := contentRoot == siteRoot

	excluded := map[string]bool{outputRoot: true, stagingRoot: true}
	if scanPublicationState {
		for _, name := range []string{
			cfg.TemplateDir, cfg.StaticDir, cfg.ThemesDir, cfg.DataDir, "i18n", "archetypes",
		} {
			dir, err := safepath.Join(contentRoot, name)
			if err != nil {
				return nil, nil, err
			}
			if dir != contentRoot {
				excluded[dir] = true
			}
		}
		if safepath.CleanRelative(cfg.ThemesDir) == "." && cfg.Theme != "" {
			chain, err := themes.Chain(siteRoot, cfg)
			if err != nil {
				return nil, nil, err
			}
			for _, theme := range chain {
				excluded[theme.Dir] = true
			}
		}
	}

	err := filepath.WalkDir(contentRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == contentRoot && os.IsNotExist(walkErr) {
				return fs.SkipDir
			}
			return walkErr
		}

		if d.IsDir() {
			if excluded[path] {
				return fs.SkipDir
			}
			if scanPublicationState && path != contentRoot {
				switch d.Name() {
				case ".git", ".hg", ".svn":
					return fs.SkipDir
				}
				if safepath.IsGeneratedPublicationDir(contentRoot, outputRoot, path) {
					return fs.SkipDir
				}
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}

		if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			return nil
		}

		name := filepath.Base(path)
		if name == "_index.md" {
			potentialPages = append(potentialPages, fileEntry{path: path, isIndex: true})
		} else if name == "index.md" && !isContentRoot(path, contentRoot) {
			bundleDirs[filepath.Dir(path)] = true
			potentialPages = append(potentialPages, fileEntry{path: path, isBundle: true})
		} else {
			potentialPages = append(potentialPages, fileEntry{path: path})
		}

		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("discover content under %q: %w", contentRoot, err)
	}

	filtered := potentialPages[:0]
	for _, entry := range potentialPages {
		if !entry.isIndex && !entry.isBundle && bundleDirs[filepath.Dir(entry.path)] {
			continue
		}
		filtered = append(filtered, entry)
	}
	potentialPages = filtered

	slices.SortFunc(potentialPages, func(a, b fileEntry) int {
		return strings.Compare(a.path, b.path)
	})

	if len(potentialPages) == 0 {
		return nil, nil, nil
	}
	root, err := safepath.OpenDirectory(siteRoot, contentRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("open content directory %q: %w", contentRoot, err)
	}
	defer root.Close()

	var pages []Page
	var sections []Section
	parent, parentPath := root, "."
	defer func() {
		if parent != root && parent != nil {
			_ = parent.Close()
		}
	}()
	for _, entry := range potentialPages {
		rel, err := filepath.Rel(contentRoot, entry.path)
		if err != nil {
			return nil, nil, fmt.Errorf("compute relative path for %q: %w", entry.path, err)
		}
		if dir := filepath.Dir(rel); dir != parentPath {
			if parent != root {
				_ = parent.Close()
			}
			parent, parentPath = root, dir
			if dir != "." {
				parent, err = safepath.OpenDirectoryAt(root, dir)
				if err != nil {
					return nil, nil, fmt.Errorf("open source directory for %q: %w", entry.path, err)
				}
			}
		}

		source := contentFile{path: entry.path, rel: filepath.ToSlash(rel), parent: parent}
		if entry.isIndex {
			section, err := source.loadSection(cfg)
			if err != nil {
				return nil, nil, err
			}
			sections = append(sections, section)
		} else {
			page, err := source.loadPage(entry.isBundle)
			if err != nil {
				return nil, nil, err
			}
			pages = append(pages, page)
		}
	}

	sections = synthesizeImplicitSections(pages, sections, cfg)

	slices.SortFunc(pages, func(a, b Page) int {
		return strings.Compare(a.RelativePath, b.RelativePath)
	})
	slices.SortFunc(sections, func(a, b Section) int {
		return strings.Compare(a.SectionPath, b.SectionPath)
	})

	return pages, sections, nil
}

func synthesizeImplicitSections(pages []Page, sections []Section, cfg config.SiteConfig) []Section {
	existingPaths := map[string]bool{}
	for _, s := range sections {
		existingPaths[s.SectionPath] = true
	}

	dirsWithPages := map[string]bool{}
	for _, page := range pages {
		if page.SectionPath != "" {
			dirsWithPages[page.SectionPath] = true
		}
	}

	var implicit []Section
	for dirPath := range dirsWithPages {
		if existingPaths[dirPath] {
			continue
		}

		base := filepath.Base(dirPath)
		implicit = append(implicit, Section{
			SourcePath:    "",
			RelativePath:  filepath.ToSlash(filepath.Join(dirPath, "_index.md")),
			SectionPath:   dirPath,
			Title:         TitleCase(strings.ReplaceAll(base, "-", " ")),
			Slug:          DeriveSlug(base),
			URL:           "/" + dirPath + "/",
			PaginateBy:    0,
			PaginatePath:  cfg.Sections.PaginatePath,
			SortBy:        cfg.Sections.DefaultSortBy,
			Transparent:   false,
			GenerateFeeds: false,
			Sections:      nil,
			Pages:         nil,
			Extra:         map[string]any{},
		})
	}

	return append(sections, implicit...)
}

type contentFile struct {
	path   string
	rel    string
	parent *os.Root
}

func (f contentFile) parse(kind string) (frontmatter.Document, error) {
	data, err := safepath.ReadFileAt(f.parent, filepath.Base(f.path))
	if err != nil {
		return frontmatter.Document{}, fmt.Errorf("read %s file %q: %w", kind, f.path, err)
	}
	doc, err := frontmatter.Parse(data)
	if err != nil {
		return frontmatter.Document{}, fmt.Errorf("parse %s file %q: %w", kind, f.path, err)
	}
	return doc, nil
}

func (f contentFile) loadSection(cfg config.SiteConfig) (Section, error) {
	doc, err := f.parse("section")
	if err != nil {
		return Section{}, err
	}

	meta := doc.Metadata
	sectionPath := path.Dir(f.rel)
	if sectionPath == "." {
		sectionPath = ""
	}

	slug := DeriveSlug(filepath.Base(filepath.Dir(f.path)))

	return Section{
		SourcePath:    f.path,
		RelativePath:  f.rel,
		SectionPath:   sectionPath,
		BodyMarkdown:  doc.BodyMarkdown,
		Title:         strings.TrimSpace(meta.Title),
		Description:   strings.TrimSpace(meta.Description),
		Slug:          slug,
		Draft:         meta.Draft,
		Weight:        meta.Weight,
		Template:      strings.TrimSpace(meta.Template),
		PageTemplate:  strings.TrimSpace(meta.PageTemplate),
		PaginateBy:    meta.PaginateBy,
		PaginatePath:  cmp.Or(strings.TrimSpace(meta.PaginatePath), cfg.Sections.PaginatePath),
		SortBy:        cmp.Or(strings.TrimSpace(meta.SortBy), cfg.Sections.DefaultSortBy),
		Transparent:   meta.Transparent,
		GenerateFeeds: meta.GenerateFeeds,
		Extra:         meta.Extra,
	}, nil
}

// loadPage loads a regular page or, when bundle is true, an index.md page
// bundle whose sibling files become resources.
func (f contentFile) loadPage(bundle bool) (Page, error) {
	doc, err := f.parse("page")
	if err != nil {
		return Page{}, err
	}
	meta := doc.Metadata

	page := Page{
		SourcePath:     f.path,
		RelativePath:   f.rel,
		RawFrontMatter: doc.RawFrontMatter,
		BodyMarkdown:   doc.BodyMarkdown,
		Title:          strings.TrimSpace(meta.Title),
		Slug:           meta.Slug,
		Path:           strings.TrimSpace(meta.Path),
		Description:    strings.TrimSpace(meta.Description),
		Date:           meta.Date,
		Updated:        meta.Updated,
		Draft:          meta.Draft,
		Weight:         meta.Weight,
		Template:       strings.TrimSpace(meta.Template),
		Extra:          meta.Extra,
		Aliases:        meta.Aliases,
	}

	dir := path.Dir(f.rel)
	if bundle {
		page.IsBundle = true
		page.BundleDir = dir
		dir = path.Dir(dir)
		if page.Slug == "" {
			page.Slug = DeriveSlug(filepath.Base(filepath.Dir(f.path)))
		}
		if page.Resources, err = collectBundleResources(f.parent.FS()); err != nil {
			return Page{}, fmt.Errorf("collect resources for bundle %q: %w", f.path, err)
		}
	} else if page.Slug == "" {
		base := filepath.Base(f.path)
		page.Slug = DeriveSlug(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	if dir != "." {
		page.SectionPath = dir
	}
	return page, nil
}

func collectBundleResources(dir fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(dir, ".")
	if err != nil {
		return nil, err
	}

	var resources []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), ".md") {
			continue
		}
		resources = append(resources, name)
	}
	slices.Sort(resources)
	return resources, nil
}

func LoadPage(contentRoot, sourcePath string, cfg config.SiteConfig) (Page, error) {
	name := filepath.Base(sourcePath)
	if name == "_index.md" {
		return Page{}, fmt.Errorf("cannot load _index.md as a page (it is a section index)")
	}
	rel, err := filepath.Rel(contentRoot, sourcePath)
	if err != nil {
		return Page{}, fmt.Errorf("compute relative path for %q: %w", sourcePath, err)
	}
	parent, err := safepath.OpenDirectory(contentRoot, filepath.Dir(sourcePath))
	if err != nil {
		return Page{}, fmt.Errorf("open source directory for %q: %w", sourcePath, err)
	}
	defer parent.Close()
	source := contentFile{path: sourcePath, rel: filepath.ToSlash(rel), parent: parent}
	return source.loadPage(name == "index.md")
}

func isContentRoot(path, contentRoot string) bool {
	return filepath.Dir(path) == contentRoot
}

var slugTransliteration = map[rune]string{
	'ϕ': "ph",
	'φ': "ph",
	'ℓ': "l",
}

func transliterateSlug(value string) string {
	var b strings.Builder
	for _, r := range value {
		if replacement, ok := slugTransliteration[r]; ok {
			b.WriteString(replacement)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func DeriveSlug(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ToLower(value)
	value = transliterateSlug(value)

	var b strings.Builder
	lastHyphen := false

	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			lastHyphen = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(unicode.ToLower(r))
			lastHyphen = false
		case unicode.In(r, unicode.Mn, unicode.Mc) && b.Len() > 0 && !lastHyphen:
			// Marks, such as Devanagari vowel signs or Arabic harakat,
			// belong to the letter before them, as in heading IDs.
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ':
			if !lastHyphen && b.Len() > 0 {
				b.WriteByte('-')
				lastHyphen = true
			}
		default:
			if !lastHyphen && b.Len() > 0 {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}

	return strings.Trim(b.String(), "-")
}
