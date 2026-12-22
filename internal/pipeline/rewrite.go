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
func rewriteHTML(source string, manifest Manifest, site *url.URL, document string, useDocumentBase bool) string {
	location := &url.URL{Scheme: site.Scheme, Host: site.Host, Path: path.Join("/", site.Path, document)}
	if strings.HasSuffix(document, "/") && !strings.HasSuffix(location.Path, "/") {
		location.Path += "/"
	}
	if useDocumentBase {
		location = htmlrefs.DocumentBase(source, location)
	}
	return htmlrefs.RewriteStartTags(source, func(tag atom.Atom) bool {
		switch tag {
		case atom.Link, atom.Script, atom.Img, atom.Source:
			return true
		default:
			return false
		}
	}, func(tag *html.Token) bool {
		return rewriteAssetAttributes(tag, manifest, site, location)
	})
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
			replacement, ok = htmlrefs.RewriteSrcset(attr.Val, func(value string) (string, bool) {
				return lookupManifest(manifest, value, site, base)
			})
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
