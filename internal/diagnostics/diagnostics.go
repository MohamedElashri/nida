package diagnostics

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"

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

func Check(cfg config.SiteConfig, pages []content.Page, sections []content.Section, lookup markdown.PathLookup) error {
	checker := checker{lookup: lookup}
	for _, page := range pages {
		if page.Draft && !cfg.Drafts {
			continue
		}
		checker.checkDocument(page.RelativePath, page.BodyMarkdown)
	}
	for _, section := range sections {
		if section.Draft && !cfg.Drafts {
			continue
		}
		checker.checkDocument(section.RelativePath, section.BodyMarkdown)
	}

	if len(checker.issues) == 0 {
		return nil
	}
	slices.SortFunc(checker.issues, func(a, b Issue) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Message, b.Message)
	})
	return Error{Issues: checker.issues}
}

type checker struct {
	lookup markdown.PathLookup
	issues []Issue
}

func (c *checker) checkDocument(relativePath, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}

	engine := goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote))
	doc := engine.Parser().Parse(text.NewReader([]byte(body)))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Link:
			c.checkInternalReference(relativePath, string(n.Destination))
		case *ast.Image:
			c.checkInternalReference(relativePath, string(n.Destination))
		}
		return ast.WalkContinue, nil
	})
}

func (c *checker) checkInternalReference(relativePath, destination string) {
	if !strings.HasPrefix(strings.TrimSpace(destination), "@/") {
		return
	}
	withoutPrefix := strings.TrimPrefix(strings.TrimSpace(destination), "@/")
	target, _ := route.SplitSuffix(withoutPrefix)
	if _, ok := c.lookup[target]; ok {
		return
	}
	withoutExt := strings.TrimSuffix(target, ".md")
	if _, ok := c.lookup[withoutExt]; ok {
		return
	}
	c.add(relativePath, fmt.Sprintf("broken internal link %q", destination))
}

// CheckImages validates the local image URLs in rendered HTML against the
// files registered by the output plan.
func CheckImages(site, document *url.URL, source string, hasFile func(string) bool, errorPage bool) []Issue {
	base := document
	baseReference := htmlrefs.BaseReference(source)
	if baseReference != nil {
		base = document.ResolveReference(baseReference)
	}
	tokens := html.NewTokenizer(strings.NewReader(source))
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
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokens.Token()
		if token.Data != "img" && token.Data != "source" {
			continue
		}
		for _, attr := range token.Attr {
			switch {
			case token.Data == "img" && attr.Key == "src":
				check(attr.Val)
			case attr.Key == "srcset":
				for start, end := range htmlrefs.SrcsetURLs(attr.Val) {
					check(attr.Val[start:end])
				}
			}
		}
	}
	return issues
}

func (c *checker) add(path, message string) {
	c.issues = append(c.issues, Issue{Path: path, Message: message})
}
