package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
)

func TestRewriteCSSPointsReferencesAtFingerprints(t *testing.T) {
	manifest := Manifest{
		"fonts/a.woff2": "fonts/a.11111111.woff2",
		"img/bg.png":    "img/bg.22222222.png",
	}
	css := `@font-face{src:url("../fonts/a.woff2") format("woff2")}` +
		`.a{background:url('../img/bg.png?v=1#x')}` +
		`.b{background:url(/blog/fonts/a.woff2)}` +
		`.c{background:url(data:image/png;base64,AAAA)}` +
		`.d{background:url(https://cdn.example.com/a.woff2)}` +
		`.e{background:url(missing.png)}`

	got := rewriteCSS(css, cssReferences(css, "css/site.css", "/blog"), manifest)
	want := `@font-face{src:url("../fonts/a.11111111.woff2") format("woff2")}` +
		`.a{background:url('../img/bg.22222222.png?v=1#x')}` +
		`.b{background:url(/blog/fonts/a.11111111.woff2)}` +
		`.c{background:url(data:image/png;base64,AAAA)}` +
		`.d{background:url(https://cdn.example.com/a.woff2)}` +
		`.e{background:url(missing.png)}`
	if got != want {
		t.Fatalf("rewriteCSS() =\n%s\nwant\n%s", got, want)
	}
}

func TestRewriteCSSWithoutBasePath(t *testing.T) {
	manifest := Manifest{"fonts/a.woff2": "fonts/a.11111111.woff2"}
	source := `src:url(/fonts/a.woff2) url(fonts/a.woff2)`
	got := rewriteCSS(source, cssReferences(source, "site.css", ""), manifest)
	want := `src:url(/fonts/a.11111111.woff2) url(fonts/a.11111111.woff2)`
	if got != want {
		t.Fatalf("rewriteCSS() = %q, want %q", got, want)
	}
}

func TestRewriteCSSUsesURLTokensAndPreservesEscaping(t *testing.T) {
	manifest := Manifest{
		"img/logo with space.svg": "img/logo with space.11111111.svg",
		"img/plain.svg":           "img/plain.22222222.svg",
		"img/clock:face.svg":      "img/clock:face.33333333.svg",
	}
	source := `/* url(../img/plain.svg) */
.sample::before { content: 'Use url("../img/plain.svg").'; }
.sample { --label: @import "../img/plain.svg"; }
.hero { background: URL( "../img/logo%20with%20space.svg?theme=light#shape" ); }
.root { background: url('/my%20blog/img/logo%20with%20space.svg'); }
.escaped { background: url(../img\2f logo\20 with\ space.svg\3f x=1\#shape); }
.encoded { background: url(../img%2Fclock%3Aface.svg); }
`
	want := `/* url(../img/plain.svg) */
.sample::before { content: 'Use url("../img/plain.svg").'; }
.sample { --label: @import "../img/plain.svg"; }
.hero { background: URL( "../img/logo%20with%20space.11111111.svg?theme=light#shape" ); }
.root { background: url('/my%20blog/img/logo%20with%20space.11111111.svg'); }
.escaped { background: url(../img\2f logo%20with%20space.11111111.svg\3f x=1\#shape); }
.encoded { background: url(../img%2Fclock%3Aface.33333333.svg); }
`
	got := rewriteCSS(source, cssReferences(source, "css/site.css", "/my%20blog"), manifest)
	if got != want {
		t.Fatalf("rewriteCSS() =\n%s\nwant\n%s", got, want)
	}
}

func TestEmitStylesheetsWritesImportsFirst(t *testing.T) {
	out := t.TempDir()
	manifest := Manifest{"fonts/a.woff2": "fonts/a.11111111.woff2"}
	pending := []pendingStylesheet{
		{rel: "main.css", data: []byte(`@IMPORT /* comment */ "theme%20base.css?media=screen";body{font:1em x}`)},
		{rel: "theme base.css", data: []byte(`/* url(main.css) */@font-face{src:url(fonts/a.woff2)}`)},
	}
	if err := emitStylesheets(pending, manifest, "", testFileEmitter(out)); err != nil {
		t.Fatalf("emitStylesheets: %v", err)
	}

	theme := readOutput(t, out, manifest["theme base.css"])
	if !strings.Contains(theme, "fonts/a.11111111.woff2") {
		t.Fatalf("theme.css not rewritten: %q", theme)
	}
	main := readOutput(t, out, manifest["main.css"])
	wantImport := `@IMPORT /* comment */ "` + strings.ReplaceAll(filepath.Base(manifest["theme base.css"]), " ", "%20") + `?media=screen"`
	if !strings.Contains(main, wantImport) {
		t.Fatalf("main.css import not rewritten to %q: %q", wantImport, main)
	}
}

func TestEmitStylesheetsSurvivesImportCycle(t *testing.T) {
	out := t.TempDir()
	manifest := Manifest{}
	pending := []pendingStylesheet{
		{rel: "a.css", data: []byte(`@import "b.css";`)},
		{rel: "b.css", data: []byte(`@import "a.css";`)},
	}
	if err := emitStylesheets(pending, manifest, "", testFileEmitter(out)); err != nil {
		t.Fatalf("emitStylesheets: %v", err)
	}
	if manifest["a.css"] == "" || manifest["b.css"] == "" {
		t.Fatalf("expected both stylesheets fingerprinted, manifest %v", manifest)
	}
}

func TestEmitStaticFingerprintsAssetsReferencedFromCSS(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "static", "site.css"), `@font-face{src:url("fonts/a.woff2") format("woff2")}`)
	writeFile(t, filepath.Join(dir, "static", "fonts", "a.woff2"), "font bytes")

	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/blog/"
	cfg.StaticDir = "static"
	cfg.OutputDir = "public"
	cfg.Pipeline.Fingerprint = true
	cfg.Pipeline.MinifyCSS = true

	out := filepath.Join(dir, cfg.OutputDir)
	manifest, err := EmitStatic(dir, cfg, testFileEmitter(out), EmitOptions{})
	if err != nil {
		t.Fatalf("EmitStatic: %v", err)
	}
	font := manifest["fonts/a.woff2"]
	css := readOutput(t, out, manifest["site.css"])
	if !strings.Contains(css, filepath.Base(font)) {
		t.Fatalf("site.css %q does not reference %s", css, font)
	}

	sum := sha256.Sum256([]byte(css))
	if want := "site." + hex.EncodeToString(sum[:])[:8] + ".css"; manifest["site.css"] != want {
		t.Fatalf("site.css fingerprint %s does not hash the rewritten bytes (want %s)", manifest["site.css"], want)
	}
	if original := readOutput(t, out, "site.css"); !strings.Contains(original, `url("fonts/a.woff2")`) {
		t.Fatalf("unfingerprinted site.css lost its original reference: %q", original)
	}

	var written Manifest
	if err := json.Unmarshal([]byte(readOutput(t, out, "manifest.json")), &written); err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	if written["site.css"] != manifest["site.css"] {
		t.Fatalf("manifest.json has %q for site.css, want %q", written["site.css"], manifest["site.css"])
	}
}

func readOutput(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
