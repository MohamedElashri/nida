package htmlrefs

// SrcsetURLs yields the byte range of each URL in a srcset attribute, leaving
// descriptors and separators available to callers that rewrite the URLs.
func SrcsetURLs(srcset string) func(func(start, end int) bool) {
	return func(yield func(start, end int) bool) {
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
			if !yield(start, end) {
				return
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
	}
}

func srcsetSpace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'
}
