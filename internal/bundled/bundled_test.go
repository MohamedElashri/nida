package bundled

import (
	"regexp"
	"strings"
	"testing"
)

func TestMathFilesResolve(t *testing.T) {
	latinModern, err := MathLatinModern.Files()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]string{}
	for _, f := range latinModern {
		byPath[f.Path] = string(f.Content)
	}
	prefix := MathLatinModern.Dir() + "/"
	css := byPath[prefix+"latin-modern.css"]
	fonts := regexp.MustCompile(`url\('([^']+\.woff2)'\)`).FindAllStringSubmatch(css, -1)
	if !strings.Contains(css, "math {") || len(fonts) != 1 || !strings.HasPrefix(byPath[prefix+fonts[0][1]], "wOF2") {
		t.Fatalf("expected the stylesheet to reference one bundled WOFF2 font, got %s", css)
	}
	if byPath[prefix+"GUST-FONT-LICENSE.txt"] == "" {
		t.Fatal("expected the Latin Modern Math license to be shipped")
	}
	local, err := MathLocal.Files()
	if err != nil {
		t.Fatal(err)
	}
	if len(local) != 1 || local[0].Path != MathLocal.Dir()+"/local.css" || !strings.Contains(string(local[0].Content), "math {") || strings.Contains(string(local[0].Content), "url(") {
		t.Fatalf("expected only the stylesheet and no font for the local option, got %v", local)
	}
}

func TestUsedDetectsLinkedLibraries(t *testing.T) {
	pages := []string{`<p>no styles</p>`, `<link rel="stylesheet" href="/blog/` + MathLocal.Dir() + `/local.css">`}
	used := Used(pages)
	if len(used) != 1 || used[0].Name != "math-local" {
		t.Fatalf("unexpected libraries %+v", used)
	}
	if _, ok := Math("none"); ok {
		t.Fatal(`math_font = "none" must ship no stylesheet`)
	}
	lib, _ := Math("latin-modern")
	if got := string(lib.Tags("/blog")); got != `<link rel="stylesheet" href="/blog/vendor/math-`+mathAssetsVersion+`/latin-modern.css">` {
		t.Fatalf("unexpected tags %s", got)
	}
}
