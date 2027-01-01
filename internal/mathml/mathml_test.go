package mathml

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderInlineAndDisplay(t *testing.T) {
	inline, err := Render(`e^{i\pi} + 1 = 0`, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inline, `<math xmlns="http://www.w3.org/1998/Math/MathML" display="inline">`) || !strings.Contains(inline, `<msup><mi>e</mi>`) {
		t.Fatalf("unexpected inline MathML %s", inline)
	}
	display, err := Render(`\frac{a}{b}`, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(display, `display="block"`) || !strings.Contains(display, "<mfrac>") {
		t.Fatalf("unexpected display MathML %s", display)
	}
	again, err := Render(`\frac{a}{b}`, false)
	if err != nil || !strings.Contains(again, `display="inline"`) || !strings.Contains(again, "<mfrac>") {
		t.Fatalf("inline and display results must be cached separately, got %q, %v", again, err)
	}
}

func TestRenderAlignAndEscapeText(t *testing.T) {
	got, err := Render(`\begin{align}x&=\operatorname{rank} A\\y&=\mathscr{L}\text{ < B & C}\end{align}`, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<mtable `, `<mi>rank</mi>`, "<mi>\u2112</mi>", `&lt; B &amp; C`} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %s", want, got)
		}
	}
	if rows := strings.Count(got, "<mtr>"); rows != 2 {
		t.Fatalf("expected two aligned rows, got %d in %s", rows, got)
	}
}

func TestRenderReportsTeXErrors(t *testing.T) {
	for _, tex := range []string{`\frac{1}{`, `\notacommand x`} {
		_, err := Render(tex, false)
		var mathErr *Error
		if !errors.As(err, &mathErr) {
			t.Fatalf("%s: expected a math error, got %#v", tex, err)
		}
		if strings.Contains(err.Error(), "\u0332") || !strings.HasPrefix(err.Error(), "math ") {
			t.Fatalf("unexpected message %q", err.Error())
		}
	}
}
