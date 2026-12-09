package pipeline

import (
	"net/url"
	"path"
	"strings"

	"github.com/MohamedElashri/nida/internal/htmlrefs"
	"github.com/MohamedElashri/nida/internal/route"
	"golang.org/x/net/html"
)

// rewriteHTML changes asset attributes on real HTML tags. Unchanged tokens
// retain their original bytes, including text containing HTML examples.
func rewriteHTML(source string, manifest Manifest, baseURL, document string) string {
	if len(manifest) == 0 {
		return source
	}
	site, err := url.Parse(baseURL)
	if err != nil {
		return source
	}
	location := &url.URL{Scheme: site.Scheme, Host: site.Host, Path: path.Join("/", site.Path, document)}
	base := htmlrefs.DocumentBase(source, location)
	tokens := html.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	offset, copied := 0, 0
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		end := offset + len(tokens.Raw())
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			tag := tokens.Token()
			if rewriteAssetAttributes(&tag, manifest, site, base) {
				out.WriteString(source[copied:offset])
				out.WriteString(tag.String())
				copied = end
			}
		}
		offset = end
	}
	if copied == 0 {
		return source
	}
	out.WriteString(source[copied:])
	return out.String()
}

func rewriteAssetAttributes(tag *html.Token, manifest Manifest, site, base *url.URL) bool {
	changed := false
	for i, attr := range tag.Attr {
		var replacement string
		var ok bool
		switch {
		case tag.Data == "link" && attr.Key == "href",
			(tag.Data == "script" || tag.Data == "img" || tag.Data == "source") && attr.Key == "src":
			replacement, ok = lookupManifest(manifest, attr.Val, site, base)
		case (tag.Data == "img" || tag.Data == "source") && attr.Key == "srcset":
			replacement, ok = rewriteSrcset(attr.Val, manifest, site, base)
		}
		if ok {
			tag.Attr[i].Val = replacement
			changed = true
		}
	}
	return changed
}

func lookupManifest(manifest Manifest, value string, site, base *url.URL) (string, bool) {
	value = strings.TrimSpace(value)
	if route.IsAbsoluteURL(value) {
		return "", false
	}
	ref, suffix := route.SplitSuffix(value)
	if ref == "" {
		return "", false
	}
	relative, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	target, ok := htmlrefs.OutputPath(site, base.ResolveReference(relative))
	if !ok {
		return "", false
	}
	mapped, ok := manifest[path.Clean(target)]
	if !ok {
		return "", false
	}
	// Hashed files live next to their originals, so keep the reference's
	// directory syntax and escape only the substituted filename.
	return ref[:strings.LastIndex(ref, "/")+1] + url.PathEscape(path.Base(mapped)) + suffix, true
}

func rewriteSrcset(srcset string, manifest Manifest, site, base *url.URL) (string, bool) {
	var out strings.Builder
	copied := 0
	for i := 0; i < len(srcset); {
		if srcsetSpace(srcset[i]) || srcset[i] == ',' {
			i++
			continue
		}
		start := i
		for i < len(srcset) && !srcsetSpace(srcset[i]) {
			i++
		}
		// Commas within a URL are significant, including in data URLs.
		end := i
		for end > start && srcset[end-1] == ',' {
			end--
		}
		if mapped, ok := lookupManifest(manifest, srcset[start:end], site, base); ok {
			out.WriteString(srcset[copied:start])
			out.WriteString(mapped)
			copied = end
		}
		if end < i {
			continue
		}
		// Skip this candidate's descriptors up to the next top-level comma.
		depth := 0
		for i < len(srcset) {
			ch := srcset[i]
			i++
			if ch == ',' && depth == 0 {
				break
			}
			if ch == '(' {
				depth++
			} else if ch == ')' && depth > 0 {
				depth--
			}
		}
	}
	if copied == 0 {
		return srcset, false
	}
	out.WriteString(srcset[copied:])
	return out.String(), true
}

func srcsetSpace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'
}
