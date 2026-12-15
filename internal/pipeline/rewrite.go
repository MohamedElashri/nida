package pipeline

import (
	"net/url"
	"path"
	"strings"

	"github.com/MohamedElashri/nida/internal/htmlrefs"
	"github.com/MohamedElashri/nida/internal/route"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// rewriteHTML changes asset attributes on real HTML tags. Unchanged tokens
// retain their original bytes, including text containing HTML examples.
func rewriteHTML(source string, manifest Manifest, site *url.URL, document string) string {
	location := &url.URL{Scheme: site.Scheme, Host: site.Host, Path: path.Join("/", site.Path, document)}
	base := htmlrefs.DocumentBase(source, location)
	tokens := html.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	var attrs []html.Attribute
	offset, copied := 0, 0
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		end := offset + len(tokens.Raw())
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			name, more := tokens.TagName()
			switch name := atom.Lookup(name); name {
			case atom.Link, atom.Script, atom.Img, atom.Source:
				attrs = attrs[:0]
				for more {
					var key, value []byte
					key, value, more = tokens.TagAttr()
					attrs = append(attrs, html.Attribute{Key: atom.String(key), Val: string(value)})
				}
				tag := html.Token{Type: kind, Data: name.String(), Attr: attrs}
				if rewriteAssetAttributes(&tag, manifest, site, base) {
					if copied == 0 {
						out.Grow(len(source))
					}
					out.WriteString(source[copied:offset])
					out.WriteString(tag.String())
					copied = end
				}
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
	ref, suffix := route.SplitSuffix(value)
	if ref == "" {
		return "", false
	}
	relative, err := url.Parse(ref)
	if err != nil || relative.Path == "" {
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
	for start, end := range htmlrefs.SrcsetURLs(srcset) {
		if mapped, ok := lookupManifest(manifest, srcset[start:end], site, base); ok {
			out.WriteString(srcset[copied:start])
			out.WriteString(mapped)
			copied = end
		}
	}
	if copied == 0 {
		return srcset, false
	}
	out.WriteString(srcset[copied:])
	return out.String(), true
}
