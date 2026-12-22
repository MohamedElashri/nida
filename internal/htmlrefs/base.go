package htmlrefs

import (
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// DocumentBase returns the URL against which the document's relative URLs resolve.
func DocumentBase(source string, document *url.URL) *url.URL {
	if ref := BaseReference(source); ref != nil {
		return document.ResolveReference(ref)
	}
	return document
}

var baseTag = regexp.MustCompile(`(?i)<base`)

// BaseReference returns the first active HTML base URL. A template's
// contents belong to a separate document fragment.
func BaseReference(source string) *url.URL {
	if !baseTag.MatchString(source) {
		return nil
	}
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return nil
	}
	for node := range documentElements(root) {
		if node.Namespace != "" || node.DataAtom != atom.Base {
			continue
		}
		for _, attr := range node.Attr {
			if attr.Key == "href" {
				base, err := url.Parse(strings.TrimSpace(attr.Val))
				if err != nil {
					return nil
				}
				switch base.Scheme {
				case "", "http", "https":
					return base
				default:
					return nil
				}
			}
		}
	}
	return nil
}

// FragmentIDs returns the IDs and legacy named anchors in the active document.
func FragmentIDs(source string) map[string]bool {
	ids := make(map[string]bool)
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return ids
	}
	for node := range documentElements(root) {
		for _, attr := range node.Attr {
			if attr.Namespace == "" && (attr.Key == "id" ||
				attr.Key == "name" && node.Namespace == "" && node.DataAtom == atom.A) {
				ids[attr.Val] = true
			}
		}
	}
	return ids
}

func documentElements(root *html.Node) func(func(*html.Node) bool) {
	return func(yield func(*html.Node) bool) {
		for node := root.FirstChild; node != nil; {
			if node.Type == html.ElementNode && !yield(node) {
				return
			}
			if node.FirstChild != nil && (node.Namespace != "" || node.DataAtom != atom.Template) {
				node = node.FirstChild
				continue
			}
			for node != root && node.NextSibling == nil {
				node = node.Parent
			}
			if node == root {
				return
			}
			node = node.NextSibling
		}
	}
}

// IsDocumentRelative reports whether changing the document path can
// change the URL to which this reference resolves.
func IsDocumentRelative(ref *url.URL) bool {
	return ref == nil || !ref.IsAbs() && ref.Host == "" && !strings.HasPrefix(ref.Path, "/")
}

// OutputPath maps a resolved same-origin URL under the site's base path to a
// decoded output path. URLs outside the published site have no output path.
func OutputPath(site, target *url.URL) (string, bool) {
	if !strings.EqualFold(site.Scheme, target.Scheme) ||
		!strings.EqualFold(site.Hostname(), target.Hostname()) ||
		port(site) != port(target) || target.Opaque != "" {
		return "", false
	}
	prefix := strings.TrimRight(site.Path, "/")
	return strings.CutPrefix(target.Path, prefix+"/")
}

func port(location *url.URL) string {
	if explicit := location.Port(); explicit != "" {
		return explicit
	}
	switch strings.ToLower(location.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}
