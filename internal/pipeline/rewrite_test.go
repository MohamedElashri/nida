package pipeline

import "testing"

func TestHTMLFragmentRewriterUsesArticleDirectory(t *testing.T) {
	rewrite := HTMLFragmentRewriter("https://example.com/docs/", Manifest{"posts/image.png": "posts/image.hash.png"})
	const source = `<img srcset="../image.png?width=1#detail 1x">`
	const want = `<img srcset="../image.hash.png?width=1#detail 1x">`
	if got := rewrite("/posts/article/", source); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRewriteHTMLPreservesBasePath(t *testing.T) {
	manifest := Manifest{
		"style.css": "style.12345678.css",
	}

	got := applyHTMLRewrite(`<link rel="stylesheet" href="/nida/style.css">`, manifest, "https://example.com/nida", "index.html")
	want := `<link rel="stylesheet" href="/nida/style.12345678.css">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLRewritesSrcsetCandidates(t *testing.T) {
	manifest := Manifest{
		"images/photo.480w.jpg": "images/photo.aaaaaaaa.jpg",
		"images/photo.768w.jpg": "images/photo.bbbbbbbb.jpg",
	}

	got := applyHTMLRewrite(`<img src="/nida/images/photo.jpg" srcset="/nida/images/photo.480w.jpg 480w, /nida/images/photo.768w.jpg 768w">`, manifest, "https://example.com/nida", "index.html")
	want := `<img src="/nida/images/photo.jpg" srcset="/nida/images/photo.aaaaaaaa.jpg 480w, /nida/images/photo.bbbbbbbb.jpg 768w">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLRewritesPictureSourceSrcset(t *testing.T) {
	manifest := Manifest{
		"images/photo.480w.jpg": "images/photo.aaaaaaaa.jpg",
	}

	got := applyHTMLRewrite(`<source srcset="/images/photo.480w.jpg 480w">`, manifest, "https://example.com", "index.html")
	want := `<source srcset="/images/photo.aaaaaaaa.jpg 480w">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLRewritesFontPreload(t *testing.T) {
	manifest := Manifest{
		"fonts/site.woff2": "fonts/site.12345678.woff2",
	}

	got := applyHTMLRewrite(`<link rel="preload" href="/fonts/site.woff2" as="font" type="font/woff2" crossorigin>`, manifest, "https://example.com", "index.html")
	want := `<link rel="preload" href="/fonts/site.12345678.woff2" as="font" type="font/woff2" crossorigin="">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLLeavesExternalAssets(t *testing.T) {
	manifest := Manifest{
		"style.css": "style.12345678.css",
	}

	got := applyHTMLRewrite(`<link rel="stylesheet" href="https://cdn.example.com/style.css">`, manifest, "https://example.com", "index.html")
	want := `<link rel="stylesheet" href="https://cdn.example.com/style.css">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLMatchesOnlyTheBasePath(t *testing.T) {
	manifest := Manifest{"css/main.css": "css/main.2708d73b.css"}

	got := applyHTMLRewrite(`<link href="/sub/css/main.css"><link href="/blog/css/main.css">`, manifest, "https://example.com/blog", "index.html")
	want := `<link href="/sub/css/main.css"><link href="/blog/css/main.2708d73b.css">`
	if got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLResolvesReferencesFromTheirDocument(t *testing.T) {
	manifest := Manifest{
		"site.css":               "site.root.css",
		"posts/images/cover.jpg": "posts/images/cover.hashed.jpg",
	}
	html := `<link href="site.css"><link href="../../site.css"><img src="../images/cover.jpg">`
	want := `<link href="site.css"><link href="../../site.root.css"><img src="../images/cover.hashed.jpg">`
	if got := applyHTMLRewrite(html, manifest, "https://example.com", "posts/example/index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLHandlesQuotedURLsAndPreservesRawText(t *testing.T) {
	manifest := Manifest{"css/theme color.css": "css/theme color.12345678.css"}
	source := `<LINK href='/css/theme%20color.css?v=1&amp;size=2#dark' data-href="/css/theme%20color.css"><script>const sample = '<link href="/css/theme%20color.css">';</script><!-- <link href="/css/theme%20color.css"> -->`
	want := `<link href="/css/theme%20color.12345678.css?v=1&amp;size=2#dark" data-href="/css/theme%20color.css"><script>const sample = '<link href="/css/theme%20color.css">';</script><!-- <link href="/css/theme%20color.css"> -->`
	if got := applyHTMLRewrite(source, manifest, "https://example.com", "index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLKeepsEscapedAssetPathsLocal(t *testing.T) {
	manifest := Manifest{
		"gallery/sub/cover shot.svg": "gallery/sub/cover shot.12345678.svg",
		"gallery/clock:face.svg":     "gallery/clock:face.12345678.svg",
	}
	source := `<base href="../../gallery/">` +
		`<img src="sub%2fcover%20shot.svg?v=2#mark">` +
		`<img src="clock%3Aface.svg" srcset="/docs%2Fgallery/sub%2Fcover%20shot.svg 2x">`
	want := `<base href="../../gallery/">` +
		`<img src="sub%2fcover%20shot.12345678.svg?v=2#mark">` +
		`<img src="clock%3Aface.12345678.svg" srcset="/docs%2Fgallery/sub%2Fcover%20shot.12345678.svg 2x">`
	if got := applyHTMLRewrite(source, manifest, "https://example.com/docs/", "articles/post/index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLPreservesSrcsetDataURLsAndDelimiters(t *testing.T) {
	manifest := Manifest{"photo.webp": "photo.12345678.webp"}
	source := `<img srcset="data:image/gif;base64,abc 1x,  photo.webp 2x">`
	want := `<img srcset="data:image/gif;base64,abc 1x,  photo.12345678.webp 2x">`
	if got := applyHTMLRewrite(source, manifest, "https://example.com", "index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLUsesTheFirstBaseWithAnHref(t *testing.T) {
	manifest := Manifest{
		"shared/logo.svg":     "shared/logo.shared.svg",
		"posts/item/logo.svg": "posts/item/logo.local.svg",
		"logo.svg":            "logo.root.svg",
	}
	source := `<base target="_blank"><base href="../../shared/"><base href="/docs/"><img src="logo.svg?v=2#mark" srcset="logo.svg 2x">`
	want := `<base target="_blank"><base href="../../shared/"><base href="/docs/"><img src="logo.shared.svg?v=2#mark" srcset="logo.shared.svg 2x">`
	if got := applyHTMLRewrite(source, manifest, "https://example.com/docs/", "posts/item/index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}

	source = `<base href="https://cdn.example.net/"><img src="/docs/logo.svg" srcset="logo.svg 2x">`
	if got := applyHTMLRewrite(source, manifest, "https://example.com/docs/", "index.html"); got != source {
		t.Fatalf("rewriteHTML() = %q, want %q", got, source)
	}
}

func TestRewriteHTMLIgnoresTemplateBaseAndRewritesSameOriginAbsoluteURLs(t *testing.T) {
	manifest := Manifest{"style.css": "style.local.css", "shared/style.css": "shared/style.shared.css"}
	source := "<template><base href=\"/shared/\"></template><link href=\"style.css\"><link href=\"https://example.com/style.css?rev=1#main\">"
	want := "<template><base href=\"/shared/\"></template><link href=\"style.local.css\"><link href=\"https://example.com/style.local.css?rev=1#main\">"
	if got := applyHTMLRewrite(source, manifest, "https://example.com/", "index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func TestRewriteHTMLFallsBackFromNonWebDocumentBase(t *testing.T) {
	manifest := Manifest{"style.css": "style.local.css"}
	source := "<base href=\"mailto:editor@example.com\"><link href=\"style.css\">"
	want := "<base href=\"mailto:editor@example.com\"><link href=\"style.local.css\">"
	if got := applyHTMLRewrite(source, manifest, "https://example.com/", "index.html"); got != want {
		t.Fatalf("rewriteHTML() = %q, want %q", got, want)
	}
}

func applyHTMLRewrite(source string, manifest Manifest, baseURL, document string) string {
	return HTMLRewriter(baseURL, manifest)(document, source)
}
