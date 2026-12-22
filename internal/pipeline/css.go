package pipeline

import (
	"fmt"
	"iter"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/MohamedElashri/nida/internal/route"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

// pendingStylesheet is a stylesheet held back while fingerprinting until
// every other asset has its hashed name, so its references can point at
// those names and its own hash covers the bytes that are served.
type pendingStylesheet struct {
	rel    string
	source string
	data   []byte
}

type cssReference struct {
	start, end int // raw filename span within the stylesheet
	target     string
}

// emitStylesheets rewrites and fingerprints held-back stylesheets. A
// stylesheet that imports another waits for it, so the import can name the
// imported file's hash; an import cycle is written with what is known.
func emitStylesheets(pending []pendingStylesheet, manifest Manifest, basePath string, emit EmitFile) error {
	waiting := make(map[string]bool, len(pending))
	references := make(map[string][]cssReference, len(pending))
	for _, sheet := range pending {
		waiting[sheet.rel] = true
		references[sheet.rel] = cssReferences(string(sheet.data), sheet.rel, basePath)
	}
	write := func(sheet pendingStylesheet) error {
		css := rewriteCSS(string(sheet.data), references[sheet.rel], manifest)
		if err := emitFingerprint(sheet.rel, sheet.source, []byte(css), manifest, emit); err != nil {
			return fmt.Errorf("fingerprint %q: %w", sheet.rel, err)
		}
		delete(waiting, sheet.rel)
		return nil
	}
	for len(waiting) > 0 {
		progress := false
		for _, sheet := range pending {
			if !waiting[sheet.rel] || importsWaiting(sheet.rel, references[sheet.rel], waiting) {
				continue
			}
			if err := write(sheet); err != nil {
				return err
			}
			progress = true
		}
		if progress {
			continue
		}
		for _, sheet := range pending {
			if waiting[sheet.rel] {
				if err := write(sheet); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func importsWaiting(sheet string, references []cssReference, waiting map[string]bool) bool {
	for _, ref := range references {
		if ref.target != sheet && waiting[ref.target] {
			return true
		}
	}
	return false
}

// rewriteCSS changes filenames within URL tokens and copies all other bytes.
func rewriteCSS(source string, references []cssReference, manifest Manifest) string {
	var out strings.Builder
	copied := 0
	for _, ref := range references {
		if mapped, ok := manifest[ref.target]; ok {
			if copied == 0 {
				out.Grow(len(source))
			}
			out.WriteString(source[copied:ref.start])
			// A colon in a bare relative filename must not turn it into a URL scheme.
			out.WriteString(strings.ReplaceAll(url.PathEscape(path.Base(mapped)), ":", "%3A"))
			copied = ref.end
		}
	}
	if copied == 0 {
		return source
	}
	out.WriteString(source[copied:])
	return out.String()
}

func cssReferences(source, sheet, basePath string) []cssReference {
	basePath, err := url.PathUnescape(basePath)
	if err != nil {
		return nil
	}
	var refs []cssReference
	for start, end := range cssURLValues(source) {
		value, rawOffsets := decodeCSSEscapes(source[start:end])
		refPath, _ := route.SplitSuffix(value)
		ref, err := url.Parse(refPath)
		if err != nil || ref.IsAbs() || ref.Host != "" || strings.HasPrefix(refPath, "//") || ref.Path == "" || strings.HasSuffix(ref.Path, "/") {
			continue
		}
		target := path.Join(path.Dir(sheet), ref.Path)
		if strings.HasPrefix(ref.Path, "/") {
			var withinSite bool
			target, withinSite = strings.CutPrefix(path.Clean(ref.Path), basePath+"/")
			if !withinSite {
				continue
			}
		}
		nameStart := strings.LastIndexByte(refPath, '/') + 1
		for _, slash := range []string{"%2f", "%2F"} {
			if i := strings.LastIndex(refPath, slash); i >= 0 {
				nameStart = max(nameStart, i+len(slash))
			}
		}
		pathEnd := len(refPath)
		if rawOffsets != nil {
			nameStart, pathEnd = rawOffsets[nameStart], rawOffsets[pathEnd]
		}
		refs = append(refs, cssReference{start + nameStart, start + pathEnd, target})
	}
	return refs
}

// cssURLValues yields the raw value spans of real url() tokens and quoted
// top-level @import sources, excluding surrounding quotes and whitespace.
func cssURLValues(source string) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		lexer := css.NewLexer(parse.NewInputString(source))
		pos, depth, wantImport := 0, 0, false
		for kind, token := lexer.Next(); kind != css.ErrorToken; kind, token = lexer.Next() {
			start := pos
			pos += len(token)
			switch kind {
			case css.WhitespaceToken, css.CommentToken:
				continue
			case css.AtKeywordToken:
				name, _ := decodeCSSEscapes(string(token))
				wantImport = depth == 0 && strings.EqualFold(name, "@import")
				continue
			case css.LeftBraceToken, css.LeftParenthesisToken, css.LeftBracketToken, css.FunctionToken:
				depth++
			case css.RightBraceToken, css.RightParenthesisToken, css.RightBracketToken:
				depth = max(0, depth-1)
			case css.URLToken:
				from, to := cssURLTokenValue(source[start:pos])
				if from < to && !yield(start+from, start+to) {
					return
				}
			case css.StringToken:
				if wantImport && cssQuoted(string(token)) && !yield(start+1, pos-1) {
					return
				}
			}
			wantImport = false
		}
	}
}

const cssWhitespace = " \t\r\n\f"

func cssURLTokenValue(token string) (int, int) {
	open := strings.IndexByte(token, '(')
	if open < 0 || !strings.HasSuffix(token, ")") {
		return 0, 0
	}
	inner := token[open+1 : len(token)-1]
	value := strings.TrimLeft(inner, cssWhitespace)
	start := open + 1 + len(inner) - len(value)
	if value == "" {
		return 0, 0
	}
	if value[0] == '\'' || value[0] == '"' {
		value = strings.TrimRight(value, cssWhitespace)
		if !cssQuoted(value) {
			return 0, 0
		}
		return start + 1, start + len(value) - 1
	}
	// An escaped space belongs to the URL. Stop only at whitespace the
	// lexer treated as padding after an unquoted URL.
	end := 0
	for end < len(value) && !strings.ContainsRune(cssWhitespace, rune(value[end])) {
		if value[end] != '\\' {
			end++
		} else {
			_, end = cssEscape(value, end+1)
		}
	}
	return start, start + end
}

func cssQuoted(value string) bool {
	if len(value) < 2 || value[0] != value[len(value)-1] {
		return false
	}
	backslashes := 0
	for i := len(value) - 2; i > 0 && value[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 0
}

// decodeCSSEscapes records the source byte of each decoded byte so a URL
// filename can be replaced without reserializing its directory or suffix.
func decodeCSSEscapes(value string) (string, []int) {
	if !strings.ContainsRune(value, '\\') {
		return value, nil
	}
	var decoded strings.Builder
	offsets := make([]int, 0, len(value)+1)
	for i := 0; i < len(value); {
		at := i
		if value[i] != '\\' {
			decoded.WriteByte(value[i])
			offsets = append(offsets, i)
			i++
			continue
		}
		ch, next := cssEscape(value, i+1)
		i = next
		if ch >= 0 {
			n, _ := decoded.WriteRune(ch)
			for range n {
				offsets = append(offsets, at)
			}
		}
	}
	return decoded.String(), append(offsets, len(value))
}

// cssEscape consumes the characters after a backslash. A negative rune is a
// line continuation, with no character in the decoded CSS value.
func cssEscape(value string, start int) (rune, int) {
	if start == len(value) {
		return utf8.RuneError, start
	}
	end := start
	var ch rune
	for ; end < min(start+6, len(value)); end++ {
		digit := strings.IndexByte("0123456789abcdef", value[end]|0x20)
		if digit < 0 {
			break
		}
		ch = ch*16 + rune(digit)
	}
	if end > start {
		if end < len(value) && strings.ContainsRune(cssWhitespace, rune(value[end])) {
			end = cssWhitespaceEnd(value, end)
		}
		if ch == 0 || !utf8.ValidRune(ch) {
			ch = utf8.RuneError
		}
		return ch, end
	}
	if strings.ContainsRune("\n\r\f", rune(value[start])) {
		return -1, cssWhitespaceEnd(value, start)
	}
	ch, size := utf8.DecodeRuneInString(value[start:])
	return ch, start + size
}

func cssWhitespaceEnd(value string, start int) int {
	if value[start] == '\r' && start+1 < len(value) && value[start+1] == '\n' {
		return start + 2
	}
	return start + 1
}
