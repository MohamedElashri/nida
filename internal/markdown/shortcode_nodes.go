package markdown

import (
	"bytes"
	"fmt"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	kindShortcodeInline = ast.NewNodeKind("ShortcodeInline")
	kindShortcodeBlock  = ast.NewNodeKind("ShortcodeBlock")
)

type shortcodeReplacement struct {
	marker string
	html   string
	name   string
	block  bool
}

type shortcodeInline struct {
	ast.BaseInline
	offset int
}

func (n *shortcodeInline) Kind() ast.NodeKind { return kindShortcodeInline }

func (n *shortcodeInline) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

type shortcodeBlock struct {
	ast.BaseBlock
	offset int
}

func (n *shortcodeBlock) Kind() ast.NodeKind { return kindShortcodeBlock }

func (n *shortcodeBlock) IsRaw() bool { return true }

func (n *shortcodeBlock) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

type shortcodeInlineParser struct {
	replacements map[int]shortcodeReplacement
}

func (shortcodeInlineParser) Trigger() []byte { return []byte{'@'} }

func (p shortcodeInlineParser) Parse(_ ast.Node, reader text.Reader, _ parser.Context) ast.Node {
	line, segment := reader.PeekLine()
	match, ok := p.replacements[segment.Start]
	if !ok || match.block || !bytes.HasPrefix(line, []byte(match.marker)) {
		return nil
	}
	reader.Advance(len(match.marker))
	return &shortcodeInline{offset: segment.Start}
}

type shortcodeBlockParser struct {
	replacements map[int]shortcodeReplacement
}

func (shortcodeBlockParser) Trigger() []byte { return []byte{'@'} }

func (p shortcodeBlockParser) Open(_ ast.Node, reader text.Reader, ctx parser.Context) (ast.Node, parser.State) {
	line, segment := reader.PeekLine()
	start := ctx.BlockOffset()
	if start < 0 {
		return nil, parser.NoChildren
	}
	offset := segment.Start + start - segment.Padding
	match, ok := p.replacements[offset]
	if !ok || !match.block || !bytes.Equal(bytes.TrimRight(line[start:], " \t\r\n"), []byte(match.marker)) {
		return nil, parser.NoChildren
	}
	reader.AdvanceToEOL()
	return &shortcodeBlock{offset: offset}, parser.NoChildren
}

func (shortcodeBlockParser) Continue(ast.Node, text.Reader, parser.Context) parser.State {
	return parser.Close
}

func (shortcodeBlockParser) Close(ast.Node, text.Reader, parser.Context) {}
func (shortcodeBlockParser) CanInterruptParagraph() bool                 { return false }
func (shortcodeBlockParser) CanAcceptIndentedLine() bool                 { return false }

type shortcodeRenderer struct {
	replacements map[int]shortcodeReplacement
}

func (r shortcodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindShortcodeInline, r.render)
	reg.Register(kindShortcodeBlock, r.render)
}

func (r shortcodeRenderer) render(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	_, err := w.WriteString(r.replacements[shortcodeOffset(node)].html)
	return ast.WalkContinue, err
}

func shortcodeOffset(node ast.Node) int {
	switch n := node.(type) {
	case *shortcodeInline:
		return n.offset
	case *shortcodeBlock:
		return n.offset
	default:
		return -1
	}
}

// A placeholder consumed as part of a URL, attribute, or other Markdown
// syntax has no shortcode node. Report that instead of emitting a marker.
func validateShortcodePlacement(doc ast.Node, replacements map[int]shortcodeReplacement) error {
	if len(replacements) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(replacements))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if offset := shortcodeOffset(node); offset >= 0 {
				seen[offset] = true
			}
		}
		return ast.WalkContinue, nil
	})
	firstMissing := -1
	for offset := range replacements {
		if !seen[offset] && (firstMissing < 0 || offset < firstMissing) {
			firstMissing = offset
		}
	}
	if firstMissing >= 0 {
		return fmt.Errorf("shortcode %q must appear as Markdown text", replacements[firstMissing].name)
	}
	return nil
}
