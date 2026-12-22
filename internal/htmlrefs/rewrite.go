package htmlrefs

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// RewriteStartTags serializes only tags changed by rewrite. A nil include
// function selects every start tag. Other markup retains its original bytes.
func RewriteStartTags(source string, include func(atom.Atom) bool, rewrite func(*html.Token) bool) string {
	tokens := html.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	var attrs []html.Attribute
	offset, copied := 0, 0
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		end := offset + len(tokens.Raw())
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			name, more := tokens.TagName()
			knownName := atom.Lookup(name)
			if include == nil || include(knownName) {
				attrs = attrs[:0]
				for more {
					var key, value []byte
					key, value, more = tokens.TagAttr()
					attrs = append(attrs, html.Attribute{Key: atom.String(key), Val: string(value)})
				}
				tag := html.Token{Type: kind, Data: atom.String(name), DataAtom: knownName, Attr: attrs}
				if rewrite(&tag) {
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

// RewriteSrcset replaces selected candidate URLs, keeping their original
// descriptors and separators.
func RewriteSrcset(srcset string, rewrite func(string) (string, bool)) (string, bool) {
	var out strings.Builder
	copied := 0
	for start, end := range SrcsetURLs(srcset) {
		if replacement, ok := rewrite(srcset[start:end]); ok {
			out.WriteString(srcset[copied:start])
			out.WriteString(replacement)
			copied = end
		}
	}
	if copied == 0 {
		return srcset, false
	}
	out.WriteString(srcset[copied:])
	return out.String(), true
}
