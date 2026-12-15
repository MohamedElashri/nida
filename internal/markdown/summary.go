package markdown

import (
	"regexp"
	"strings"
)

// summaryMarker splits a page into summary and remainder, as in Hugo and
// Zola. It must sit on its own line.
var summaryMarker = regexp.MustCompile(`^\s*<!--\s*more\s*-->\s*$`)

// splitSummary removes the first marker outside code and returns the body,
// the Markdown before the marker, and whether one was found.
func splitSummary(source string) (body, summary string, found bool) {
	if !strings.Contains(source, "<!--") {
		return source, "", false
	}
	// A fence closes with a run of the same character at least as long,
	// so a ``` line inside a ```` block does not.
	fenceChar, fenceLen := byte(0), 0
	for rest := source; rest != ""; {
		line, next, _ := strings.Cut(rest, "\n")
		offset := len(source) - len(rest)
		rest = next
		trimmed := strings.TrimSpace(line)
		n := fenceRun(trimmed)
		if fenceChar == 0 && n >= 3 {
			fenceChar, fenceLen = trimmed[0], n
			continue
		}
		if fenceChar != 0 {
			if n >= fenceLen && trimmed[0] == fenceChar && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar = 0
			}
			continue
		}
		if summaryMarker.MatchString(line) {
			before := source[:offset]
			return before + "\n" + rest, before, true
		}
	}
	return source, "", false
}

// firstParagraph returns the first top-level <p> element of rendered HTML,
// used as the summary for pages without a marker.
func firstParagraph(html string) string {
	start := strings.Index(html, "<p>")
	if start < 0 {
		return ""
	}
	end := strings.Index(html[start:], "</p>")
	if end < 0 {
		return ""
	}
	return html[start : start+end+len("</p>")]
}
