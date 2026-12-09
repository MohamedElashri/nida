package htmlrefs

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// DocumentBase returns the URL against which the document's relative URLs
// resolve. The first base element with an href takes precedence.
func DocumentBase(source string, document *url.URL) *url.URL {
	tokens := html.NewTokenizer(strings.NewReader(source))
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := tokens.Token()
		if tag.Data != "base" {
			continue
		}
		for _, attr := range tag.Attr {
			if attr.Key != "href" {
				continue
			}
			base, err := url.Parse(strings.TrimSpace(attr.Val))
			if err != nil {
				return document
			}
			return document.ResolveReference(base)
		}
	}
	return document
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
