package diagnostics

import (
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/htmlrefs"
	"github.com/MohamedElashri/nida/internal/markdown"
	"github.com/MohamedElashri/nida/internal/route"
)

type Issue struct {
	Path    string
	Message string
}

type Error struct {
	Issues []Issue
}

func (e Error) Error() string {
	var b strings.Builder
	b.WriteString("content diagnostics failed")
	for _, issue := range e.Issues {
		b.WriteString("\n- ")
		if issue.Path != "" {
			b.WriteString(issue.Path)
			b.WriteString(": ")
		}
		b.WriteString(issue.Message)
	}
	return b.String()
}

// Check validates content paths and collects fragments to check after templates render.
func Check(cfg config.SiteConfig, pages []content.Page, sections []content.Section, lookup markdown.PathLookup) ([]FragmentLink, error) {
	checker := checker{
		lookup: lookup,
		parser: goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote)).Parser(),
	}
	for _, page := range pages {
		if page.Draft && !cfg.Drafts {
			continue
		}
		checker.checkDocument(page.RelativePath, page.BodyMarkdown)
	}
	for _, section := range sections {
		checker.checkDocument(section.RelativePath, section.BodyMarkdown)
	}

	return checker.fragments, issuesError(checker.issues)
}

func issuesError(issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	slices.SortFunc(issues, func(a, b Issue) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Message, b.Message)
	})
	return Error{Issues: issues}
}

type checker struct {
	parser    parser.Parser
	lookup    markdown.PathLookup
	issues    []Issue
	fragments []FragmentLink
}

// FragmentLink is an internal content reference whose target path exists.
type FragmentLink struct {
	source, destination, target, fragment string
}

func (c *checker) checkDocument(relativePath, body string) {
	// Goldmark keeps the source bytes of link and image destinations.
	if !strings.Contains(body, "@/") {
		return
	}

	doc := c.parser.Parse(text.NewReader([]byte(body)))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Link:
			c.checkInternalReference(relativePath, string(n.Destination), true)
		case *ast.Image:
			c.checkInternalReference(relativePath, string(n.Destination), false)
		}
		return ast.WalkContinue, nil
	})
}

func (c *checker) checkInternalReference(relativePath, destination string, checkFragment bool) {
	destination = strings.TrimSpace(destination)
	if !strings.HasPrefix(destination, "@/") {
		return
	}
	resolved, ok := c.lookup.Resolve(destination)
	if !ok {
		c.issues = append(c.issues, Issue{Path: relativePath, Message: fmt.Sprintf("broken internal link %q", destination)})
		return
	}
	if !checkFragment {
		return
	}
	target, suffix := route.SplitSuffix(resolved)
	_, fragment, _ := strings.Cut(html.UnescapeString(suffix), "#")
	fragment, _, _ = strings.Cut(fragment, ":~:")
	if fragment == "" {
		return
	}
	if decoded, err := url.PathUnescape(fragment); err == nil {
		fragment = decoded
	}
	if !strings.EqualFold(fragment, "top") {
		c.fragments = append(c.fragments, FragmentLink{relativePath, destination, target, fragment})
	}
}

// CheckFragments checks local content links against the final template output.
func CheckFragments(links []FragmentLink, pages map[string]string) error {
	ids := make(map[string]map[string]bool)
	var issues []Issue
	for _, link := range links {
		targetIDs, checked := ids[link.target]
		if !checked {
			targetIDs = htmlrefs.FragmentIDs(pages[link.target])
			ids[link.target] = targetIDs
		}
		if !targetIDs[link.fragment] {
			issues = append(issues, Issue{Path: link.source, Message: fmt.Sprintf("broken internal link %q (fragment %q not found)", link.destination, link.fragment)})
		}
	}
	return issuesError(issues)
}

// CheckImages validates the local image URLs in rendered HTML against the
// files registered by the output plan.
func CheckImages(site, document *url.URL, source string, hasFile func(string) bool, errorPage bool) []Issue {
	base := document
	baseReference := htmlrefs.BaseReference(source)
	if baseReference != nil {
		base = document.ResolveReference(baseReference)
	}
	var issues []Issue
	seen := map[string]bool{}
	check := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		ref, err := url.Parse(value)
		if err != nil {
			issues = append(issues, Issue{Path: document.Path, Message: fmt.Sprintf("invalid image URL %q", value)})
			return
		}
		if ref.Path == "" {
			return
		}
		if errorPage && htmlrefs.IsDocumentRelative(baseReference) && htmlrefs.IsDocumentRelative(ref) {
			issues = append(issues, Issue{Path: document.Path, Message: fmt.Sprintf("404 image URL %q needs a root-relative or absolute URL", value)})
			return
		}
		if target, local := htmlrefs.OutputPath(site, base.ResolveReference(ref)); local && !hasFile(target) {
			issues = append(issues, Issue{Path: document.Path, Message: fmt.Sprintf("missing image asset %q (output %q)", value, target)})
		}
	}
	for value := range htmlrefs.ImageURLs(source) {
		check(value)
	}
	return issues
}
