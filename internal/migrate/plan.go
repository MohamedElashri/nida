package migrate

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/safepath"
)

// Source converts one kind of site. Each generator lives in its own file.
type Source interface {
	// Name is the --from value, such as "hugo".
	Name() string
	// Title is the generator's display name, such as "Hugo".
	Title() string
	// Detect reports how confident the source is that root is its kind of
	// site: 0 for no, higher for stronger evidence. It must be cheap and
	// must not fail on unexpected input.
	Detect(root string) int
	// Plan reads the site at p.Root and fills in p. It must not write
	// anything; the plan is applied only after every source file has been
	// read, so a failure leaves nothing half-written.
	Plan(p *Plan) error
}

// Plan is everything a migration will write, built before anything is.
type Plan struct {
	// Root is the absolute source site directory.
	Root string
	// realRoot is the source directory selected by the caller, with the
	// root path's symlinks resolved before reading files under it.
	realRoot string
	Config   *Config
	Report   *Report

	files        map[string]*planned
	order        []string
	destinations *output.Plan
	// skip holds absolute directories that walks must not enter, such as
	// the destination when it is inside the source.
	skip []string
	// candidates are translated templates to try before falling back to
	// the starter set; see Run.
	candidates map[string][]byte
	// placeholders are stand-in shortcode templates; see Placeholder.
	placeholders map[string][]byte
	// unsafeHTML is set when migrated content uses raw HTML.
	unsafeHTML bool
}

type planned struct {
	dest   string
	origin string // source-relative path, for the report
	data   []byte
	from   string // absolute source path to copy, when data is nil
	doc    *Document
	// oldURL is the page's URL on the old site, for content documents.
	oldURL string
}

func newPlan(root string, report *Report) *Plan {
	return &Plan{
		Root:         root,
		Config:       &Config{},
		Report:       report,
		files:        map[string]*planned{},
		destinations: output.NewPlan(nil),
		candidates:   map[string][]byte{},
	}
}

// Write plans a generated file. dest is relative to the new site root, in
// forward-slash form. origin is the source-relative file it came from, or
// "" for generated files.
func (p *Plan) Write(dest string, data []byte, origin string) {
	p.add(&planned{dest: dest, origin: origin, data: data})
}

// Copy plans copying a source file unchanged.
func (p *Plan) Copy(dest, origin string) {
	from, ok := p.sourcePath(origin)
	if !ok {
		p.Report.Add(Manual, origin, 0, "Not migrated: `%s` is outside the source site.", origin)
		return
	}
	if info, err := os.Lstat(from); err == nil && p.skipNonRegular(origin, info.Mode()) {
		return
	}
	p.add(&planned{dest: dest, origin: origin, from: from})
}

// sourcePath resolves a source-relative path, refusing paths that leave
// the source site, so a config value such as "../../secret" cannot pull
// outside files into the migrated site.
func (p *Plan) sourcePath(rel string) (string, bool) {
	clean := path.Clean(strings.TrimPrefix(filepath.ToSlash(rel), "/"))
	if !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", false
	}
	if p.realRoot == "" {
		p.realRoot = realPath(p.Root)
	}
	full := filepath.Join(p.realRoot, filepath.FromSlash(clean))
	// A path may not exist yet. The operation using it reports I/O errors.
	real, err := filepath.EvalSymlinks(full)
	return full, err != nil || real == p.realRoot || within(p.realRoot, real)
}

// Page plans a content document. dest must be under content/. oldURL is
// the page's URL on the old site, or "" if it is not known; after the
// plan is written, pages whose Nida URL differs get a path or alias.
func (p *Plan) Page(dest string, doc *Document, origin, oldURL string) {
	if HasRawHTML(doc.Body) {
		p.unsafeHTML = true
	}
	p.add(&planned{dest: dest, origin: origin, doc: doc, oldURL: oldURL})
}

// Preserve plans copying a source file into _migration/original/ for
// reference, for files such as templates that have no Nida equivalent.
func (p *Plan) Preserve(origin string) {
	p.Copy(path.Join(preservedDir, origin), origin)
}

// Template plans a translated template, such as templates/post.html. The
// migrated site uses translated templates only if it builds with them;
// otherwise it gets the starter templates and these are kept in
// _migration/translated-templates/ for reference.
func (p *Plan) Template(name string, data []byte) {
	p.candidates[name] = data
}

// UsesRawHTML records that content needs raw HTML to render as before.
func (p *Plan) UsesRawHTML() { p.unsafeHTML = true }

// Planned reports whether dest has already been planned.
func (p *Plan) Planned(dest string) bool {
	_, ok := p.files[dest]
	return ok
}

// Doc returns the planned document at dest, or nil.
func (p *Plan) Doc(dest string) *Document {
	if f, ok := p.files[dest]; ok {
		return f.doc
	}
	return nil
}

func (p *Plan) add(f *planned) {
	f.dest = path.Clean(strings.TrimPrefix(filepath.ToSlash(f.dest), "/"))
	if f.dest == "." || f.dest == ".." || strings.HasPrefix(f.dest, "../") {
		p.Report.Add(Manual, f.origin, 0, "Not migrated: it maps to `%s`, which is outside the new site. Rename it.", f.dest)
		return
	}
	if existing, ok := p.files[f.dest]; ok {
		p.Report.Add(Manual, f.origin, 0, "Not migrated: it maps to `%s`, which `%s` already uses. Rename one of them.", f.dest, existing.origin)
		return
	}
	source := "a generated migration file"
	if f.origin != "" {
		source = fmt.Sprintf("source file %q", f.origin)
	}
	if err := p.destinations.Emit(f.dest, source, nil); err != nil {
		p.Report.Add(Manual, f.origin, 0, "Not migrated: %v. Rename one of the files.", err)
		return
	}
	p.files[f.dest] = f
	p.order = append(p.order, f.dest)
}

// Exists reports whether a source-relative path exists.
func (p *Plan) Exists(rel string) bool {
	full, ok := p.sourcePath(rel)
	if !ok {
		return false
	}
	_, err := os.Stat(full)
	return err == nil
}

// ReadFile reads a source-relative file.
func (p *Plan) ReadFile(rel string) ([]byte, error) {
	file, err := p.openFile(rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}

func (p *Plan) openFile(rel string) (*os.File, error) {
	full, ok := p.sourcePath(rel)
	if !ok {
		return nil, fmt.Errorf("%s is outside the source site", rel)
	}
	return safepath.OpenFile(p.realRoot, full)
}

// vcsDirs are never walked and never reported.
var vcsDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// skippedDirs are dependency, cache, and build directories of the
// supported generators. They are skipped anywhere, and reported when they
// sit inside a directory being migrated, in case the site needs them.
var skippedDirs = map[string]bool{
	"node_modules": true, ".jekyll-cache": true, ".sass-cache": true,
	"__pycache__": true, ".hugo_build.lock": true,
}

// rootOnlyDirs are skipped only at the top of the source site, where they
// hold dependencies; inside static/, for example, vendor/ is site content.
var rootOnlyDirs = map[string]bool{"vendor": true, ".bundle": true, ".cache": true}

// Walk visits the regular files under the source-relative directory dir,
// passing each file's source-relative path. It skips version control,
// dependency, and cache directories, hidden files other than .well-known
// and .htaccess, and the destination. Symlinks and other non-regular file
// entries are skipped and reported.
func (p *Plan) Walk(dir string, fn func(rel string) error) error {
	start, ok := p.sourcePath(dir)
	if !ok {
		p.Report.Add(Manual, dir, 0, "Not migrated: `%s` leads outside the source site.", dir)
		return nil
	}
	if _, err := os.Stat(start); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(start, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(p.realRoot, abs)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		name := d.Name()
		if d.IsDir() {
			if abs == start {
				return nil
			}
			switch {
			case vcsDirs[name] || slices.Contains(p.skip, abs):
				return fs.SkipDir
			case filepath.Dir(abs) == p.realRoot && (rootOnlyDirs[name] || skippedDirs[name] || hiddenName(name)):
				// Tooling at the top of the site: .github/, node_modules/.
				return fs.SkipDir
			case skippedDirs[name] || hiddenName(name):
				p.Report.Add(Review, rel, 0, "Skipped `%s/` as a dependency, cache, or hidden directory. Copy it into the migrated site by hand if the site needs it.", rel)
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink == 0 && (hiddenName(name) || name == ".DS_Store") {
			return nil
		}
		if p.skipNonRegular(rel, d.Type()) {
			return nil
		}
		return fn(rel)
	})
}

func (p *Plan) skipNonRegular(rel string, mode fs.FileMode) bool {
	if mode.IsRegular() {
		return false
	}
	if mode&fs.ModeSymlink != 0 {
		p.Report.Add(Manual, rel, 0, "Symlink not followed. Copy what it points to into the migrated site if it is needed.")
	} else {
		p.Report.Add(Manual, rel, 0, "Not migrated: expected a regular file.")
	}
	return true
}

func hiddenName(name string) bool {
	return strings.HasPrefix(name, ".") && name != ".well-known" && name != ".htaccess" && name != ".nojekyll"
}

// apply writes the plan into dest.
func (p *Plan) apply(dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, rel := range p.order {
		f := p.files[rel]
		target, err := safepath.Join(dest, filepath.FromSlash(rel))
		if err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
		if f.from != "" {
			if err := safepath.CopyFile(p.realRoot, f.from, dest, target); err != nil {
				return fmt.Errorf("write %s: %w", rel, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		data := f.data
		if f.doc != nil {
			data = f.doc.Bytes()
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	return nil
}
