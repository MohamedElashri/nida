package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/feeds"
	"github.com/MohamedElashri/nida/internal/frontmatter"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/site"
)

type urlMove struct {
	f              *planned
	rel            string
	oldURL, newURL string
}

// fixURLs routes the written site with Nida's own router and compares
// each page's URL with its URL on the old site. A page that moved gets a
// `path` (KeepURLs) or an alias (RedirectURLs), and the file is rewritten.
// Using the real router instead of predicting Nida's URLs means the result
// is right even for permalink patterns and slugs the source set.
func fixURLs(p *Plan, target, mode string) error {
	cfg, _, err := config.Load(config.Options{SiteRoot: target})
	if err != nil {
		p.Report.Add(Manual, "", 0, "The generated config.toml does not load (%v), so URLs were not checked. Fix the config and compare the old and new sitemap.xml.", err)
		return nil
	}
	for _, warning := range cfg.Warnings {
		p.Report.Add(Review, "config.toml", 0, "Config warning: %s", warning)
	}
	cfg.Drafts, cfg.Future = true, true
	pages, sections, err := content.Discover(target, cfg)
	if err != nil {
		p.Report.Add(Manual, "", 0, "Content could not be loaded (%v), so URLs were not checked.", err)
		return nil
	}
	lookup := site.BuildPathLookup(pages, sections, cfg)
	taken, fixedOutput, assetErr := servedURLs(target, cfg, pages, sections, lookup)
	if assetErr != nil {
		p.Report.Add(Manual, "", 0, "Asset outputs could not all be checked (%v). Run `nida check` to check the converted site.", assetErr)
	}

	var moves []urlMove
	contentPrefix := strings.Trim(filepath.ToSlash(cfg.ContentDir), "/") + "/"
	finalURL := map[string]string{} // content-relative path -> URL after fixes
	for rel, u := range lookup {
		finalURL[rel] = u
	}
	for _, dest := range p.order {
		f := p.files[dest]
		if f.doc == nil || f.oldURL == "" || !strings.HasPrefix(dest, contentPrefix) {
			continue
		}
		rel := strings.TrimPrefix(dest, contentPrefix)
		newURL, ok := lookup[rel]
		if !ok {
			p.Report.Add(Manual, f.origin, 0, "Nida could not route this page, so its old URL `%s` was not kept. `nida check` explains why.", f.oldURL)
			continue
		}
		oldURL, err := cleanOldURL(f.oldURL)
		if err != nil {
			p.Report.Add(Manual, f.origin, 0, "The old URL `%s` is not a valid Nida route (%v). Add a redirect for it on your web host.", f.oldURL, err)
			continue
		}
		if oldURL == newURL {
			p.Report.URLsKept++
			continue
		}
		// Keep the normal diagnostic for an exact match to a fixed route.
		// The output plan catches other collisions, such as a case alias
		// or a page needing a directory where a generated file is written.
		if owner := taken[oldURL]; owner == "" || lookup[owner] == oldURL {
			if err := fixedOutput.CheckPageClaim(oldURL); err != nil {
				p.Report.Add(Manual, f.origin, 0, "The old URL `%s` conflicts with the site's output (%v), so this page moved to `%s`.", oldURL, err, newURL)
				continue
			}
		}
		moves = append(moves, urlMove{f, rel, oldURL, newURL})
	}

	selected, conflicts := planURLMoves(moves, pages, lookup, taken, mode)
	for _, m := range moves {
		if !selected[m.rel] {
			if err := conflicts[m.rel]; err != nil {
				p.Report.Add(Manual, m.f.origin, 0, "The old URL `%s` conflicts with the site's output (%v), so this page moved to `%s`.", m.oldURL, err, m.newURL)
			} else {
				p.Report.Add(Manual, m.f.origin, 0, "The old URL `%s` is now used by %s, so this page moved to `%s`. Decide which one keeps the URL.", m.oldURL, taken[m.oldURL], m.newURL)
			}
			continue
		}
		if mode == RedirectURLs {
			aliases := frontmatter.StringList(m.f.doc.Values()["aliases"])
			oldPath := strings.ReplaceAll(m.oldURL, "%", "%25")
			if !slices.Contains(aliases, oldPath) {
				aliases = append(aliases, oldPath)
			}
			if err := m.f.doc.Set("aliases", aliases); err != nil {
				return err
			}
			p.Report.Add(Changed, m.f.origin, 0, "Page moved to its Nida URL; the old URL redirects there through `aliases`.")
		} else {
			if err := m.f.doc.Set("path", strings.ReplaceAll(m.oldURL, "%", "%25")); err != nil {
				return err
			}
			finalURL[m.rel] = m.oldURL
			p.Report.Add(Changed, m.f.origin, 0, "Set `path` so the page keeps its old URL.")
		}
		p.Report.URLsMoved++
		full := filepath.Join(target, filepath.FromSlash(contentPrefix+m.rel))
		if err := os.WriteFile(full, m.f.doc.Bytes(), 0o644); err != nil {
			return err
		}
	}
	checkBundleResources(p, pages, finalURL, contentPrefix)
	return nil
}

// planURLMoves validates tentative changes against the portable output paths
// of regular pages. The caller has already checked against fixed artifacts.
func planURLMoves(moves []urlMove, pages []content.Page, lookup, taken map[string]string, mode string) (map[string]bool, map[string]error) {
	conflicts := map[string]error{}
	keepURLs := mode == KeepURLs
	selected := map[string]bool{}
	if !keepURLs {
		for _, move := range moves {
			if _, occupied := taken[move.oldURL]; !occupied {
				selected[move.rel] = true
			}
		}
	}
	for {
		if keepURLs {
			selected = settleURLMoves(moves, taken, conflicts)
		}
		if len(selected) == 0 {
			break
		}
		plan := planPageOutputs(pages, lookup, func(rel string) bool { return keepURLs && selected[rel] })
		ctx := context.Background()
		before := len(conflicts)
		for _, move := range moves {
			if !selected[move.rel] {
				continue
			}
			if err := plan.AddPages(ctx, []render.Page{{URL: move.oldURL}}); err != nil {
				conflicts[move.rel] = err
				delete(selected, move.rel)
			}
		}
		if !keepURLs || len(conflicts) == before {
			break
		}
		// A rejected path restores the page's default path. Check again in
		// case another candidate depended on that output path being freed.
	}
	if keepURLs && len(conflicts) > 0 {
		retryURLMoves(moves, pages, lookup, taken, selected, conflicts)
	}
	if keepURLs {
		for _, move := range moves {
			if selected[move.rel] && taken[move.newURL] == move.rel {
				delete(taken, move.newURL)
			}
		}
	}
	for _, move := range moves {
		if selected[move.rel] {
			taken[move.oldURL] = "`" + move.rel + "`"
		}
	}
	return selected, conflicts
}

func planPageOutputs(pages []content.Page, paths map[string]string, omit func(string) bool) *output.Plan {
	plan := output.NewPlan(nil)
	ctx := context.Background()
	for _, page := range pages {
		if url, ok := paths[page.RelativePath]; ok && (omit == nil || !omit(page.RelativePath)) {
			// Existing conflicts are reported by the migration check.
			_ = plan.AddPages(ctx, []render.Page{{URL: url}})
		}
	}
	return plan
}

// Recheck rejected outputs once the surviving moves are known. Test dependent
// moves together so a chain or swap can release all its default paths at once.
func retryURLMoves(moves []urlMove, pages []content.Page, lookup, taken map[string]string, selected map[string]bool, conflicts map[string]error) {
	paths := maps.Clone(lookup)
	pending := make(map[string]urlMove, len(moves))
	for _, move := range moves {
		if selected[move.rel] {
			paths[move.rel] = move.oldURL
		} else if owner := taken[move.oldURL]; owner == "" || lookup[owner] == move.oldURL {
			// Fixed outputs and duplicate defaults cannot move out of the way.
			pending[move.rel] = move
		}
	}
	plan := planPageOutputs(pages, paths, nil)
	for {
		changed := false
		for _, move := range moves {
			if _, ok := pending[move.rel]; !ok {
				continue
			}
			var group []urlMove
			members := map[string]bool{}
			for next, ok := move, true; ok && !members[next.rel]; next, ok = pending[taken[next.oldURL]] {
				group = append(group, next)
				members[next.rel] = true
			}
			if err := checkRetryPaths(plan, pages, paths, group, members); err != nil {
				conflicts[move.rel] = err
				continue
			}
			for _, member := range group {
				paths[member.rel] = member.oldURL
				selected[member.rel] = true
				delete(pending, member.rel)
				delete(conflicts, member.rel)
			}
			plan = planPageOutputs(pages, paths, nil)
			changed = true
		}
		if !changed {
			return
		}
	}
}

func checkRetryPaths(plan *output.Plan, pages []content.Page, paths map[string]string, group []urlMove, members map[string]bool) error {
	ctx := context.Background()
	if len(group) == 1 {
		move := group[0]
		err := plan.CheckPageClaim(move.oldURL)
		if err == nil {
			return nil
		}
		self := output.NewPlan(nil)
		_ = self.AddPages(ctx, []render.Page{{URL: move.newURL}})
		if self.CheckPageClaim(move.oldURL) == nil {
			return err
		}
		// A move can replace its own current filename, including a case change.
	}
	trial := planPageOutputs(pages, paths, func(rel string) bool { return members[rel] })
	for _, move := range group {
		if err := trial.AddPages(ctx, []render.Page{{URL: move.oldURL}}); err != nil {
			return err
		}
	}
	return nil
}

// settleURLMoves picks one move per exact destination in plan order. When
// keeping URLs, a destination becomes free if its owner also moves.
func settleURLMoves(moves []urlMove, taken map[string]string, conflicts map[string]error) map[string]bool {
	keep := make(map[string]bool, len(moves))
	claimed := make(map[string]bool, len(moves))
	for _, m := range moves {
		if claimed[m.oldURL] || conflicts[m.rel] != nil {
			continue
		}
		claimed[m.oldURL] = true
		keep[m.rel] = true
	}
	dependents := map[string][]string{}
	var blocked []string
	for _, m := range moves {
		if !keep[m.rel] {
			continue
		}
		owner, occupied := taken[m.oldURL]
		if !occupied || owner == m.rel {
			continue
		}
		if keep[owner] {
			dependents[owner] = append(dependents[owner], m.rel)
		} else {
			blocked = append(blocked, m.rel)
		}
	}
	for len(blocked) > 0 {
		rel := blocked[len(blocked)-1]
		blocked = blocked[:len(blocked)-1]
		delete(keep, rel)
		blocked = append(blocked, dependents[rel]...)
	}
	return keep
}

// servedURLs collects current URL owners and plans files whose locations do
// not depend on the moves: existing aliases, listing pages and pagination,
// built-in pages, generated files, and static files.
func servedURLs(target string, cfg config.SiteConfig, pages []content.Page, sections []content.Section, lookup map[string]string) (map[string]string, *output.Plan, error) {
	taken := map[string]string{}
	fixed := output.NewPlan(nil)
	reservePage := func(url, owner string) {
		taken[url] = owner
		// A pre-existing conflict is still reported by the migration check.
		_ = fixed.AddPages(context.Background(), []render.Page{{URL: url}})
	}
	reserveFile := func(url, owner string) {
		taken[url] = owner
		_ = fixed.Emit(strings.TrimPrefix(url, "/"), owner, nil)
	}
	for rel, u := range lookup {
		if strings.HasSuffix(rel, ".md") {
			if _, occupied := taken[u]; occupied {
				taken[u] = "multiple content files"
			} else {
				taken[u] = rel
			}
		}
	}
	for _, page := range pages {
		for _, alias := range page.Aliases {
			if a, err := route.ExplicitPage("alias", alias); err == nil {
				reservePage(a, "an alias of `"+page.RelativePath+"`")
			}
		}
	}
	reservePage(render.NotFoundURL, "Nida's generated `404.html`")
	if index, _, err := site.BuildIndex(pages, sections, cfg); err == nil {
		render.VisitListingRoutes(cfg, index, reservePage)
		for _, name := range feeds.Filenames(cfg, index) {
			reserveFile("/"+strings.TrimPrefix(name, "/"), "Nida's generated `"+name+"`")
		}
	} else {
		// A bad content index can hide pagination and implied sections, but
		// explicit sections still have usable canonical routes.
		for _, section := range sections {
			if url, err := site.ResolveSectionURL(section); err == nil {
				reservePage(url, "the section `"+url+"`")
			}
		}
	}
	for _, generated := range []struct {
		on   bool
		name string
	}{{cfg.Sitemap.Enabled, cfg.Sitemap.Filename}, {cfg.Robots.Enabled, cfg.Robots.Filename}, {cfg.Search.Enabled, cfg.Search.Filename}} {
		if generated.on {
			reserveFile("/"+generated.name, "Nida's generated `"+generated.name+"`")
		}
	}
	// Use the publication pipeline to inventory files such as compiled CSS.
	// Deferred Sass reserves deterministic paths without running a compiler.
	_, err := pipeline.EmitStatic(target, cfg, func(rel, _ string, _ io.Reader) error {
		u := "/" + rel
		owner := "the asset file `" + u + "`"
		reserveFile(u, owner)
		if path.Base(u) == "index.html" {
			taken[strings.TrimSuffix(u, "index.html")] = owner
		}
		return nil
	}, pipeline.EmitOptions{DeferSass: true, PlanOnly: true})
	if errors.Is(err, pipeline.ErrSassDeferred) {
		err = nil
	}
	return taken, fixed, err
}

// checkBundleResources reports page bundles whose resources would land on
// the same output path. Pages written as files, such as /posts/a.html and
// /posts/b.html, share their directory, so two bundles with a cover.png
// would overwrite each other; Nida's build refuses that.
func checkBundleResources(p *Plan, pages []content.Page, finalURL map[string]string, contentPrefix string) {
	owner := map[string]string{}
	for _, page := range pages {
		if !page.IsBundle || len(page.Resources) == 0 {
			continue
		}
		u, ok := finalURL[page.RelativePath]
		if !ok {
			continue
		}
		origin := contentPrefix + page.RelativePath
		if f, ok := p.files[origin]; ok && f.origin != "" {
			origin = f.origin
		}
		if route.IsFile(u) {
			p.Report.Add(Review, origin, 0, "The page is written as the file `%s`, so its bundle files are served from `%s`, next to it.", u, route.Dir(u))
		}
		for _, res := range page.Resources {
			out := route.Dir(u) + res
			if other, clash := owner[out]; clash {
				p.Report.Add(Manual, origin, 0, "Bundle file `%s` would be written to `%s`, which `%s` also writes. Rename one of them; `nida build` refuses the clash.", res, out, other)
				continue
			}
			owner[out] = origin
		}
	}
}

// cleanOldURL turns an old site URL into a Nida route: it drops any
// scheme and host, the query and fragment, decodes percent escapes, and
// treats a trailing index.html as the directory it names.
func cleanOldURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	// Only a URL with a scheme has a host; "//2024/x/" from an empty
	// Jekyll :categories is a path with a doubled slash.
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			raw = u.EscapedPath()
		}
	}
	raw, _, _ = strings.Cut(raw, "#")
	raw, _, _ = strings.Cut(raw, "?")
	for strings.Contains(raw, "//") {
		raw = strings.ReplaceAll(raw, "//", "/")
	}
	// Decode each segment on its own, so an escaped slash (%2F) cannot
	// become a path separator.
	segments := strings.Split(raw, "/")
	for i, seg := range segments {
		decoded, err := url.PathUnescape(seg)
		if err != nil {
			continue
		}
		if strings.Contains(decoded, "/") {
			return "", fmt.Errorf("segment %q holds an escaped slash", seg)
		}
		segments[i] = decoded
	}
	raw = strings.Join(segments, "/")
	if strings.HasSuffix(raw, "/index.html") || raw == "index.html" {
		raw = strings.TrimSuffix(raw, "index.html")
	}
	if raw == "" {
		raw = "/"
	}
	return route.Page("old URL", raw)
}
