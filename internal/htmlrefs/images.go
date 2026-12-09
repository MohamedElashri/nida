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
			token := tokens.Token()
			if token.Data != "img" && token.Data != "source" {
				continue
			}
			for _, attr := range token.Attr {
				switch {
				case token.Data == "img" && attr.Key == "src":
					if !yield(attr.Val) {
						return
					}
				case attr.Key == "srcset":
					for start, end := range SrcsetURLs(attr.Val) {
						if !yield(attr.Val[start:end]) {
							return
						}
					}
				}
			}
		}
	}
}
