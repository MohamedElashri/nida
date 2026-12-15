package htmlrefs

import (
	"iter"
	"strings"

	"golang.org/x/net/html"
)

// ImageURLs visits image src and responsive srcset references in document order.
func ImageURLs(source string) iter.Seq[string] {
	return func(yield func(string) bool) {
		tokens := html.NewTokenizer(strings.NewReader(source))
		for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			name, more := tokens.TagName()
			isImage := string(name) == "img"
			if !isImage && string(name) != "source" {
				continue
			}
			for more {
				var key, value []byte
				key, value, more = tokens.TagAttr()
				switch {
				case isImage && string(key) == "src":
					if !yield(string(value)) {
						return
					}
				case string(key) == "srcset":
					srcset := string(value)
					for start, end := range SrcsetURLs(srcset) {
						if !yield(srcset[start:end]) {
							return
						}
					}
				}
			}
		}
	}
}
