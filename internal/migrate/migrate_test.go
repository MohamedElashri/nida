package migrate

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/assets"
	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/site"
)

var update = flag.Bool("update", false, "rewrite the golden migration output in testdata")

// checkSite renders the fixtures and validates their file claims with Sass deferred.
func checkSite(root string) error {
	_, err := planSite(context.Background(), root, true)
	return err
}

func planSite(ctx context.Context, root string, checkAllContent bool) (*output.Plan, error) {
	cfg, cfgPath, err := config.Load(config.Options{SiteRoot: root})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	cfg.Diagnostics.Enabled = checkAllContent
	cfg.Drafts, cfg.Future = checkAllContent, checkAllContent
	state, err := site.Load(root, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	pages, err := render.RenderSite(root, cfg, state)
	if err != nil {
		return nil, err
	}
	plan, err := output.CheckPlan(root, cfg, cfgPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	if err := plan.AddPages(ctx, pages); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	opts := pipeline.EmitOptions{Context: ctx, PlanOnly: true, DeferSass: true}
	if _, err := pipeline.EmitStatic(root, cfg, plan.Emit, opts); err != nil && !errors.Is(err, pipeline.ErrSassDeferred) {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	var bundles []assets.BundlePage
	for _, page := range state.Index.AllPages {
		if page.IsBundle && len(page.Resources) > 0 {
			bundles = append(bundles, assets.BundlePage{URL: page.OutputRoute(), BundleDir: page.BundleDir, Resources: page.Resources})
		}
	}
	if err := assets.EmitBundles(root, cfg, bundles, plan.Emit, opts); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNonTemplateCheck, err)
	}
	return plan, nil
}

// writeTree creates files under root from a path-to-content map.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readTree returns every file under root, keyed by slash path.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		data, err := os.ReadFile(p)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// runGolden migrates testdata/<from>/site and compares the result with
// testdata/<from>/want. Run `go test ./internal/migrate -update` to
// accept new output after reviewing the diff.
func runGolden(t *testing.T, from string) *Result {
	t.Helper()
	src := filepath.Join("testdata", from, "site")
	dest := filepath.Join(t.TempDir(), "out")
	result, err := Run(Options{Source: src, Dest: dest, From: from, Check: checkSite})
	if err != nil {
		t.Fatalf("migrate %s: %v", from, err)
	}
	if !strings.HasPrefix(result.Report.Check, "passed") {
		t.Errorf("migrated %s site does not build: %s", from, result.Report.Check)
	}
	got := readTree(t, dest)
	wantDir := filepath.Join("testdata", from, "want")
	if *update {
		if err := os.RemoveAll(wantDir); err != nil {
			t.Fatal(err)
		}
		for name, body := range got {
			writeTree(t, wantDir, map[string]string{name: body})
		}
		return result
	}
	want := readTree(t, wantDir)
	for name, body := range want {
		if actual, ok := got[name]; !ok {
			t.Errorf("missing %s", name)
		} else if actual != body {
			t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", name, actual, body)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected file %s", name)
		}
	}
	return result
}

func TestZolaGolden(t *testing.T) {
	result := runGolden(t, "zola")
	if result.Report.URLsKept == 0 {
		t.Error("expected URLs to be checked")
	}
}

func TestRunRefusesUnsafeDestinations(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{"config.toml": "base_url = \"https://x\"\n", "content/_index.md": "+++\n+++\n"})

	nonEmpty := t.TempDir()
	writeTree(t, nonEmpty, map[string]string{"keep.txt": "x"})

	for name, dest := range map[string]string{
		"same as source":       src,
		"non-empty":            nonEmpty,
		"parent of the source": filepath.Dir(src),
	} {
		if _, err := Run(Options{Source: src, Dest: dest, From: "zola"}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(nonEmpty, "keep.txt")); string(data) != "x" {
		t.Error("existing file was touched")
	}
}

func TestRunNeverWritesToSource(t *testing.T) {
	src := filepath.Join("testdata", "zola", "site")
	before := readTree(t, src)
	if _, err := Run(Options{Source: src, Dest: filepath.Join(t.TempDir(), "out"), From: "zola"}); err != nil {
		t.Fatal(err)
	}
	after := readTree(t, src)
	if len(before) != len(after) {
		t.Fatalf("source file count changed: %d -> %d", len(before), len(after))
	}
	for name, body := range before {
		if actual, ok := after[name]; !ok || actual != body {
			t.Errorf("source file %s changed", name)
		}
	}
}

func TestRunSkipsDestinationInsideSource(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"config.toml":       "base_url = \"https://x\"\n",
		"content/_index.md": "+++\ntitle = \"Home\"\n+++\n",
		"static/a.txt":      "a",
		"content/post.md":   "+++\ntitle = \"P\"\n+++\n",
	})
	dest := filepath.Join(src, "static", "migrated")
	if _, err := Run(Options{Source: src, Dest: dest, From: "zola"}); err != nil {
		t.Fatal(err)
	}
	for name := range readTree(t, dest) {
		if strings.Contains(name, "migrated/") {
			t.Errorf("destination was copied into itself: %s", name)
		}
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out")
	result, err := Run(Options{Source: filepath.Join("testdata", "zola", "site"), Dest: dest, From: "zola", DryRun: true, Check: checkSite})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dry run created %s", dest)
	}
	if result.ReportPath != "" || !strings.Contains(result.Markdown, "# Migration report") {
		t.Errorf("dry run result: path=%q", result.ReportPath)
	}
	if result.Report.Check != "passed" {
		t.Errorf("dry run should still check the site: %s", result.Report.Check)
	}
}

func TestDetect(t *testing.T) {
	zola := t.TempDir()
	writeTree(t, zola, map[string]string{"config.toml": "base_url = \"https://x\"\ncompile_sass = true\n", "content/_index.md": "+++\n+++\n"})
	if s, err := pickSource(zola, "auto"); err != nil || s.Name() != "zola" {
		t.Errorf("detect zola: %v %v", s, err)
	}
	if _, err := pickSource(t.TempDir(), ""); err == nil {
		t.Error("an empty directory must not be detected as any generator")
	}
	if _, err := pickSource(zola, "wordpress"); err == nil {
		t.Error("unknown --from must fail")
	}
}

// urlPlan creates a site whose old URLs the test controls and checks the
// routes and static output claims after applying the migration.
func urlPlan(t *testing.T, mode string, oldURLs, staticFiles map[string]string) (map[string]string, *Report) {
	t.Helper()
	root := t.TempDir()
	report := &Report{}
	p := newPlan(root, report)
	p.Config.Set("base_url", "https://x")
	p.Config.Set("title", "T")
	p.Page("content/_index.md", NewDocument(TOML, ""), "", "")
	for _, name := range slices.Sorted(mapKeys(oldURLs)) {
		doc := NewDocument(TOML, "body\n")
		_ = doc.Set("title", name)
		p.Page("content/posts/"+name+".md", doc, name+".md", oldURLs[name])
	}
	for name, body := range staticFiles {
		p.Write(name, []byte(body), "")
	}
	files, _ := runURLFixture(t, p, mode)
	return files, report
}

func runURLFixture(t *testing.T, p *Plan, mode string) (map[string]string, *output.Plan) {
	t.Helper()
	if err := finishPlan(p); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := p.apply(dest); err != nil {
		t.Fatal(err)
	}
	if err := fixURLs(p, dest, mode); err != nil {
		t.Fatal(err)
	}
	starter, err := starterTemplates()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTemplates(dest, starter); err != nil {
		t.Fatal(err)
	}
	plan, err := planSite(t.Context(), dest, false)
	if err != nil {
		t.Fatal(err)
	}
	return readTree(t, dest), plan
}

func mapKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func TestFixURLsKeepsOldURLs(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{
		"same":    "/posts/same/",
		"moved":   "/2024/05/01/moved.html",
		"encoded": "https://old.example/blog/caf%C3%A9/?utm=x#top",
		"legacy":  "/legacy/page/index.html",
	}, nil)
	if report.URLsKept != 1 || report.URLsMoved != 3 {
		t.Errorf("kept=%d moved=%d, notes=%v", report.URLsKept, report.URLsMoved, report.Notes)
	}
	for name, want := range map[string]string{
		"content/posts/moved.md":   `path = "/2024/05/01/moved.html"`,
		"content/posts/encoded.md": `path = "/blog/café/"`,
		"content/posts/legacy.md":  `path = "/legacy/page/"`,
	} {
		if !strings.Contains(files[name], want) {
			t.Errorf("%s: want %s in:\n%s", name, want, files[name])
		}
	}
	if strings.Contains(files["content/posts/same.md"], "path") {
		t.Error("a page whose URL matches must not get a path")
	}
}

func TestFixURLsRedirectMode(t *testing.T) {
	files, _ := urlPlan(t, RedirectURLs, map[string]string{"moved": "/old/moved/"}, nil)
	if !strings.Contains(files["content/posts/moved.md"], `aliases = ["/old/moved/"]`) {
		t.Errorf("want an alias:\n%s", files["content/posts/moved.md"])
	}
}

func TestFixURLsReportsCollisions(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{
		"a": "/posts/b/", // b's new URL
		"b": "/posts/b/",
	}, nil)
	if strings.Contains(files["content/posts/a.md"], "path") {
		t.Error("a page must not take another page's URL")
	}
	if report.Count(Manual) != 1 {
		t.Errorf("expected one collision note, got %v", report.Notes)
	}
}

func TestTemplateFallback(t *testing.T) {
	root := t.TempDir()
	report := &Report{}
	p := newPlan(root, report)
	p.Config.Set("base_url", "https://x")
	p.Page("content/_index.md", NewDocument(TOML, ""), "", "")
	p.Template("templates/base.html", []byte(`{{ define "base" }}{{ .NoSuchField }}{{ end }}`))
	p.Template("templates/index.html", []byte(`{{ define "index" }}{{ template "base" . }}{{ end }}`))
	if err := finishPlan(p); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := p.apply(dest); err != nil {
		t.Fatal(err)
	}
	if err := chooseTemplates(p, dest, zolaSource{}, checkSite); err != nil {
		t.Fatal(err)
	}
	files := readTree(t, dest)
	if !strings.Contains(files["templates/base.html"], "nida-migrate.css") {
		t.Error("expected the starter base template after the translated set failed")
	}
	if _, ok := files[translatedDir+"/base.html"]; !ok {
		t.Error("translated templates must be kept for reference")
	}
	if report.Check != "passed" || report.Count(Review) != 1 {
		t.Errorf("check=%q notes=%v", report.Check, report.Notes)
	}
}

func TestReportGroupsNotes(t *testing.T) {
	r := &Report{From: "Zola"}
	r.Add(Changed, "b.md", 0, "renamed lastmod")
	r.Add(Changed, "a.md", 3, "renamed lastmod")
	r.Add(Changed, "a.md", 3, "renamed lastmod") // duplicate
	r.Add(Manual, "", 0, "set base_url")
	md := r.Markdown()
	if !strings.Contains(md, "- renamed lastmod (2 places)\n  - `a.md:3`\n  - `b.md`\n") {
		t.Errorf("notes not grouped:\n%s", md)
	}
	if strings.Index(md, "## Needs manual work") > strings.Index(md, "## Changed automatically") {
		t.Error("manual work must come first")
	}
}

func TestConfigBytesLoadInNida(t *testing.T) {
	c := &Config{}
	c.Set("base_url", "https://example.com/blog/")
	c.Set("title", `Quote "and" backslash \`)
	c.Taxonomy("tags").Set("render", true)
	c.Table("extra").Set("menu", []any{map[string]any{"name": "Blog", "url": "/blog/"}})
	c.Table("markdown").Set("unsafe_html", true)
	data, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{"config.toml": string(data)})
	cfg, _, err := config.Load(config.Options{SiteRoot: root})
	if err != nil {
		t.Fatalf("load:\n%s\n%v", data, err)
	}
	if cfg.Title != `Quote "and" backslash \` || !cfg.Markdown.UnsafeHTML || len(cfg.Taxonomies) != 1 || len(cfg.Warnings) != 0 {
		t.Errorf("config round trip: %+v\n%s", cfg, data)
	}
	if !bytes.Contains(data, []byte(`menu = [{ name = "Blog", url = "/blog/" }]`)) {
		t.Errorf("nested values must stay inline:\n%s", data)
	}
}

func TestDetectEveryFixture(t *testing.T) {
	for _, src := range Sources {
		root := filepath.Join("testdata", src.Name(), "site")
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			t.Errorf("%s fixture directory unavailable: %v", src.Name(), err)
			continue
		}
		got, err := pickSource(root, "auto")
		if err != nil {
			t.Errorf("%s fixture: %v", src.Name(), err)
			continue
		}
		if got.Name() != src.Name() {
			t.Errorf("%s fixture detected as %s", src.Name(), got.Name())
		}
		for _, other := range Sources {
			if other.Name() != src.Name() && other.Detect(root) >= src.Detect(root) {
				t.Errorf("%s fixture: %s scores %d, not below %d", src.Name(), other.Name(), other.Detect(root), src.Detect(root))
			}
		}
	}
}

func TestDetectRefusesNidaSites(t *testing.T) {
	for _, site := range []string{"example-site", "example-site-ar", "docs"} {
		root := filepath.Join("..", "..", site)
		if _, err := pickSource(root, "auto"); err == nil || !strings.Contains(err.Error(), "already a Nida site") {
			t.Errorf("%s: expected it to be recognized as a Nida site, got %v", site, err)
		}
		if s, err := pickSource(root, "zola"); err != nil || s.Name() != "zola" {
			t.Errorf("%s: an explicit --from must still work: %v", site, err)
		}
	}
}

func TestPlanRefusesPathsOutsideBothSites(t *testing.T) {
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"secret.txt": "secret"})
	root := filepath.Join(t.TempDir(), "src")
	writeTree(t, root, map[string]string{"ok.txt": "ok"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	report := &Report{}
	p := newPlan(root, report)
	p.Write("content/../../escape.txt", []byte("x"), "a.md")
	p.Write("../escape.txt", []byte("x"), "b.md")
	p.Copy("static/secret.txt", "../"+filepath.Base(outside)+"/secret.txt")
	p.Copy("static/link.txt", "link.txt")
	p.Copy("static/ok.txt", "ok.txt")
	if _, err := p.ReadFile("../x"); err == nil {
		t.Error("ReadFile must refuse paths outside the source")
	}
	if _, err := p.ReadFile("link.txt"); err == nil {
		t.Error("ReadFile must refuse symlinks")
	}
	if report.Count(Manual) != 4 {
		t.Errorf("expected 4 refusals, got %v", report.Notes)
	}

	dest := filepath.Join(t.TempDir(), "dest")
	if err := p.apply(dest); err != nil {
		t.Fatal(err)
	}
	files := readTree(t, dest)
	if len(files) != 1 || files["static/ok.txt"] != "ok" {
		t.Errorf("only the safe file may be written, got %v", files)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escape.txt")); err == nil {
		t.Error("a file escaped the destination")
	}
}

func TestPlanKeepsFirstClaimOnPortablePathCollisions(t *testing.T) {
	report := &Report{}
	p := newPlan(t.TempDir(), report)
	p.Write("static/Photos/cover.png", []byte("first"), "first.png")
	p.Write("static/Photos/Cover.png", []byte("second"), "second.png")
	p.Write("static/photos/Thumbs/bad.png", []byte("bad"), "bad.png")
	p.Write("static/Photos/Thumbs/good.png", []byte("good"), "good.png")
	p.Write("static/Photos/cover.png/nested.png", []byte("nested"), "nested.png")
	dest := t.TempDir()
	if err := p.apply(dest); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"static/Photos/cover.png":       "first",
		"static/Photos/Thumbs/good.png": "good",
	}
	if got := readTree(t, dest); !maps.Equal(got, want) {
		t.Errorf("migrated files = %v, want %v", got, want)
	}
	var skipped []string
	for _, note := range report.Notes {
		if note.Severity == Manual {
			skipped = append(skipped, note.File)
		}
	}
	if want := []string{"second.png", "bad.png", "nested.png"}; !slices.Equal(skipped, want) {
		t.Errorf("skipped sources = %v, want %v", skipped, want)
	}
}

func TestFixURLsRespectsGeneratedFiles(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{"map": "/sitemap.xml", "feed": "/feed.xml"}, nil)
	for _, name := range []string{"content/posts/map.md", "content/posts/feed.md"} {
		if strings.Contains(files[name], "path") {
			t.Errorf("%s must not take a generated file's URL:\n%s", name, files[name])
		}
	}
	if report.Count(Manual) != 2 {
		t.Errorf("expected two clash notes, got %v", report.Notes)
	}
}

func TestFixURLsLetsPagesSwapURLs(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{"a": "/posts/b/", "b": "/posts/a/"}, nil)
	if !strings.Contains(files["content/posts/a.md"], `path = "/posts/b/"`) || !strings.Contains(files["content/posts/b.md"], `path = "/posts/a/"`) {
		t.Errorf("pages should trade URLs:\n%s\n%s\n%v", files["content/posts/a.md"], files["content/posts/b.md"], report.Notes)
	}
}

func TestFixURLsKeepsDefaultsWhenMoveChainIsBlocked(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{
		"a": "/posts/b/",
		"b": "/posts/c/",
		"c": "/occupied/",
		"d": "/legacy/d/",
		"e": "/legacy/d/",
	}, map[string]string{"static/occupied/index.html": "Static page"})
	for _, title := range []string{"a", "b", "c", "e"} {
		if body := files["content/posts/"+title+".md"]; strings.Contains(body, "path =") {
			t.Errorf("blocked page %s should keep its default route:\n%s", title, body)
		}
	}
	if !strings.Contains(files["content/posts/d.md"], `path = "/legacy/d/"`) || report.URLsMoved != 1 || report.Count(Manual) != 4 {
		t.Fatalf("expected the first independent move and four conflict notes, got %+v", report)
	}
}

func TestFixURLsRejectsCollisionsBetweenPlannedOutputs(t *testing.T) {
	for _, mode := range []string{KeepURLs, RedirectURLs} {
		t.Run(mode, func(t *testing.T) {
			files, report := urlPlan(t, mode, map[string]string{
				"a": "/legacy/Guide/",
				"b": "/legacy/guide/",
				"c": "/posts/B/",
				"d": "/article.html",
				"e": "/article.html/detail/",
				"f": "/legacy/guide/",
			}, nil)
			for name, want := range map[string]string{"a": "/legacy/Guide/", "d": "/article.html"} {
				if body := files["content/posts/"+name+".md"]; !strings.Contains(body, want) {
					t.Errorf("page %s lost its old URL %q:\n%s", name, want, body)
				}
			}
			for _, name := range []string{"b", "c", "e", "f"} {
				if body := files["content/posts/"+name+".md"]; strings.Contains(body, "path =") || strings.Contains(body, "aliases =") {
					t.Errorf("page %s should keep its default route:\n%s", name, body)
				}
			}
			if report.URLsMoved != 2 || report.Count(Manual) != 4 {
				t.Fatalf("expected two preserved URLs and four conflicts, got %+v", report)
			}
			for _, note := range report.Notes {
				if note.Severity == Manual && !strings.Contains(note.Message, "conflicts with the site's output") {
					t.Errorf("expected an output conflict diagnostic, got %q", note.Message)
				}
			}
		})
	}
}

func TestFixURLsRetriesAPathFreedByRollback(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{
		"a":      "/posts/C/",
		"anchor": "/legacy/Guide/",
		"b":      "/posts/c/details/",
		"c":      "/legacy/guide/",
		"d":      "/posts/b/",
	}, nil)
	if got := files["content/posts/b.md"]; !strings.Contains(got, `path = "/posts/c/details/"`) {
		t.Fatalf("expected the available old URL to be restored:\n%s", got)
	}
	if got := files["content/posts/d.md"]; !strings.Contains(got, `path = "/posts/b/"`) {
		t.Fatalf("expected the default URL freed by the retried move:\n%s", got)
	}
	if report.URLsMoved != 3 || report.Count(Manual) != 2 {
		t.Fatalf("expected three preserved routes and two actual conflicts, got %+v", report)
	}
}

func TestFixURLsRetriesSwapAfterConflictingMoveRollsBack(t *testing.T) {
	files, report := urlPlan(t, KeepURLs, map[string]string{
		"a": "/posts/C/",
		"b": "/posts/c/",
		"c": "/posts/b/",
	}, nil)
	if got := files["content/posts/a.md"]; strings.Contains(got, "path =") {
		t.Errorf("the case-conflicting move must keep its default route:\n%s", got)
	}
	if !strings.Contains(files["content/posts/b.md"], `path = "/posts/c/"`) ||
		!strings.Contains(files["content/posts/c.md"], `path = "/posts/b/"`) {
		t.Errorf("pages must be allowed to trade URLs after rollback:\n%s\n%s", files["content/posts/b.md"], files["content/posts/c.md"])
	}
	if report.URLsMoved != 2 || report.Count(Manual) != 1 {
		t.Fatalf("expected the swap and one output conflict, got %+v", report)
	}
}

func TestFixURLsReservesGeneratedListingOutputs(t *testing.T) {
	for _, mode := range []string{KeepURLs, RedirectURLs} {
		t.Run(mode, func(t *testing.T) {
			report := &Report{}
			p := newPlan(t.TempDir(), report)
			p.Config.Set("base_url", "https://example.com/")
			p.Config.Set("title", "Test")
			p.Config.Table("sections").Set("paginate_by", 1)
			p.Config.Table("sections").Set("paginate_path", "p")
			p.Config.Taxonomy("tags").Set("render", true)
			p.Config.Taxonomy("tags").Set("paginate_by", 1)
			p.Config.Taxonomy("tags").Set("paginate_path", "q")
			oldURLs := map[string]string{
				"missing":          "/404.html",
				"case-variant":     "/404.HTML",
				"file-as-parent":   "/404.html/detail/",
				"section-first":    "/posts/p/1/",
				"section-next":     "/posts/p/2/",
				"taxonomy-first":   "/tags/go/q/1/",
				"taxonomy-next":    "/tags/go/q/2/",
				"alias-file-route": "/mirror/",
			}
			for _, name := range slices.Sorted(maps.Keys(oldURLs)) {
				doc := NewDocument(TOML, "body\n")
				_ = doc.Set("title", name)
				_ = doc.Set("tags", []string{"go"})
				if name == "missing" {
					_ = doc.Set("aliases", []string{"/mirror/index.html"})
				}
				p.Page("content/posts/"+name+".md", doc, name+".md", oldURLs[name])
			}
			_, plan := runURLFixture(t, p, mode)
			for _, claim := range []string{"404.html", "posts/p/1/index.html", "posts/p/2/index.html", "tags/go/q/1/index.html", "tags/go/q/2/index.html", "mirror/index.html"} {
				if !plan.HasFile(claim) {
					t.Errorf("the rendered site did not claim %s", claim)
				}
			}
			for name := range oldURLs {
				if !plan.HasFile("posts/" + name + "/index.html") {
					t.Errorf("page %s lost its default output path", name)
				}
			}
			if report.URLsMoved != 0 || report.Count(Manual) != len(oldURLs) {
				t.Fatalf("expected a conflict note for each old URL, got %+v", report)
			}
		})
	}
}

func TestServedURLsKeepsSectionsWhenIndexFails(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	pages := []content.Page{
		{RelativePath: "posts/a.md", SectionPath: "posts", Slug: "same"},
		{RelativePath: "posts/b.md", SectionPath: "posts", Slug: "same"},
	}
	sections := []content.Section{{RelativePath: "posts/_index.md", SectionPath: "posts"}}
	if _, _, err := site.BuildIndex(pages, sections, cfg); err == nil {
		t.Fatal("expected the fixture to have conflicting page routes")
	}
	lookup := site.BuildPathLookup(pages, sections, cfg)
	taken, plan, err := servedURLs(t.TempDir(), cfg, pages, sections, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if taken["/posts/"] == "" {
		t.Fatal("lost the section's canonical URL")
	}
	if err := plan.CheckPageClaim("/Posts/"); err == nil {
		t.Fatal("an alternative spelling of the section path was left unclaimed")
	}
}

func TestBundleResourceClashIsReported(t *testing.T) {
	root := t.TempDir()
	report := &Report{}
	p := newPlan(root, report)
	p.Config.Set("base_url", "https://x")
	p.Config.Set("title", "T")
	p.Page("content/_index.md", NewDocument(TOML, ""), "", "")
	for _, name := range []string{"a", "b"} {
		doc := NewDocument(TOML, "![c](cover.png)\n")
		_ = doc.Set("title", name)
		p.Page("content/posts/"+name+"/index.md", doc, name+"/index.md", "/posts/"+name+".html")
		p.Write("content/posts/"+name+"/cover.png", []byte(name), name+"/cover.png")
	}
	if err := finishPlan(p); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := p.apply(dest); err != nil {
		t.Fatal(err)
	}
	if err := fixURLs(p, dest, KeepURLs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, note := range report.Notes {
		if note.Severity == Manual && strings.Contains(note.Message, "cover.png") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a resource clash note, got %v", report.Notes)
	}
}

func TestSymlinkedDirectoriesStayOut(t *testing.T) {
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"foo/static/secret.txt": "secret", "foo/templates/x.html": "x"})
	src := filepath.Join(t.TempDir(), "src")
	writeTree(t, src, map[string]string{
		"config.toml":       "base_url = \"https://x\"\ntitle = \"T\"\ntheme = \"foo\"\n",
		"content/_index.md": "+++\ntitle = \"Home\"\n+++\n",
	})
	if err := os.Symlink(outside, filepath.Join(src, "themes")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := Run(Options{Source: src, Dest: dest, From: "zola"}); err != nil {
		t.Fatal(err)
	}
	for name, body := range readTree(t, dest) {
		if strings.Contains(body, "secret") || strings.Contains(name, "secret") {
			t.Errorf("a file from outside the source was migrated: %s", name)
		}
	}

	// A destination that is a symlink to the source, or to a directory
	// containing it, must be refused like the source itself.
	empty := filepath.Join(t.TempDir(), "empty-src")
	writeTree(t, empty, map[string]string{"config.toml": "base_url = \"https://x\"\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Source: empty, Dest: link, From: "zola", DryRun: true}); err == nil {
		t.Error("a destination linked to the source must be refused")
	}
	parentLink := filepath.Join(t.TempDir(), "parent")
	if err := os.Symlink(filepath.Dir(empty), parentLink); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Source: empty, Dest: parentLink, From: "zola", DryRun: true}); err == nil {
		t.Error("a destination linked to the source's parent must be refused")
	}
}

func TestMigrationAcceptsLinkedSourceRoot(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"_config.yml": "url: https://example.com\n",
		"index.md":    "---\ntitle: Home\n---\n\nWelcome.\n",
		"a.txt":       "asset",
	})
	link := filepath.Join(t.TempDir(), "site")
	if err := os.Symlink(src, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := Run(Options{Source: link, Dest: dest, From: "jekyll"}); err != nil {
		t.Fatal(err)
	}
	if asset, err := os.ReadFile(filepath.Join(dest, "static", "a.txt")); err != nil || string(asset) != "asset" {
		t.Fatalf("read migrated asset: %q, %v", asset, err)
	}
}

func TestWalkKeepsNestedVendorAndReportsSkips(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"static/vendor/lib.js":       "js",
		"static/.hidden/x.txt":       "x",
		"static/node_modules/m/i.js": "m",
		"vendor/bundle/gem.rb":       "gem",
		".github/workflows/ci.yml":   "ci",
		"static/.git/HEAD":           "ref",
	})
	report := &Report{}
	p := newPlan(root, report)
	var seen []string
	if err := p.Walk(".", func(rel string) error { seen = append(seen, rel); return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"static/vendor/lib.js"}) {
		t.Errorf("walked %v", seen)
	}
	if report.Count(Review) != 2 {
		t.Errorf("expected notes for static/.hidden and static/node_modules only, got %v", report.Notes)
	}
}

func TestFailedWriteLeavesDestinationEmpty(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read unreadable files")
	}
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"config.toml":       "base_url = \"https://x\"\ntitle = \"T\"\n",
		"content/_index.md": "+++\ntitle = \"Home\"\n+++\n",
		"static/a.txt":      "a",
		"static/locked.txt": "x",
	})
	locked := filepath.Join(src, "static", "locked.txt")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(locked, 0o644) }()
	dest := t.TempDir()
	if _, err := Run(Options{Source: src, Dest: dest, From: "zola"}); err == nil {
		t.Fatal("expected the unreadable file to fail the migration")
	}
	if entries, _ := os.ReadDir(dest); len(entries) != 0 {
		t.Errorf("destination left half-written: %v", entries)
	}
}

func TestCustomPathFieldIsNotAURL(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"hugo.toml":          "baseURL = \"https://x/\"\ntitle = \"T\"\n",
		"content/posts/a.md": "---\ntitle: A\npath: img/x.png\n---\nbody\n",
		"content/posts/b.md": "---\ntitle: B\nurl: /legacy/b/\n---\nbody\n",
		"static/img/x.png":   "png",
	})
	dest := filepath.Join(t.TempDir(), "out")
	result, err := Run(Options{Source: src, Dest: dest, From: "hugo", Check: checkSite})
	if err != nil {
		t.Fatal(err)
	}
	files := readTree(t, dest)
	a := files["content/posts/a.md"]
	if strings.Contains(a, "\npath:") || !strings.Contains(a, "path: img/x.png") {
		t.Errorf("custom path must move under extra:\n%s", a)
	}
	if !strings.Contains(files["content/posts/b.md"], "path: /legacy/b/") {
		t.Errorf("Hugo url must still become path:\n%s", files["content/posts/b.md"])
	}
	if result.Report.Check != "passed" {
		t.Errorf("check: %s", result.Report.Check)
	}
}

func TestCleanOldURL(t *testing.T) {
	for in, want := range map[string]string{
		"//2024/05/x.html":                        "/2024/05/x.html",
		"https://old.example/blog/caf%C3%A9/?a#b": "/blog/café/",
		"/a/b/index.html":                         "/a/b/",
		"posts/x":                                 "/posts/x/",
		"":                                        "/",
	} {
		got, err := cleanOldURL(in)
		if err != nil || got != want {
			t.Errorf("cleanOldURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := cleanOldURL("/a%2Fb/"); err == nil {
		t.Error("an escaped slash must not become a separator")
	}
}

func TestWithinAcceptsNamesStartingWithDots(t *testing.T) {
	root := "site"
	for path, want := range map[string]bool{
		filepath.Join("site", "..assets"):  true,
		filepath.Join("site", "a", "b"):    true,
		"site":                             false,
		filepath.Join("site", "..", "out"): false,
		"other":                            false,
	} {
		if got := within(root, path); got != want {
			t.Errorf("within(%q, %q) = %t, want %t", root, path, got, want)
		}
	}
}

func TestMigrationPreservesFilesAddedAtDestinationDuringCheck(t *testing.T) {
	dest := t.TempDir()
	keep := filepath.Join(dest, "notes.txt")
	_, err := Run(Options{
		Source: filepath.Join("testdata", "zola", "site"), Dest: dest, From: "zola",
		Check: func(stage string) error {
			if stage == dest {
				t.Fatal("migration checked its unfinished destination")
			}
			return os.WriteFile(keep, []byte("keep me"), 0o644)
		},
	})
	if err == nil {
		t.Fatal("migration replaced a destination that was no longer empty")
	}
	if value, err := os.ReadFile(keep); err != nil || string(value) != "keep me" {
		t.Fatalf("unrelated file changed: %q, %v", value, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("unfinished migration reached the destination: %v", err)
	}
}
