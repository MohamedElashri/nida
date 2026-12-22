package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/migrate"
)

func TestCheckValidatesFragmentsInPublishedPages(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run(&stdout, &stderr, []string{"init", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("content/posts/Travel Notes.md", "+++\ntitle = \"Travel Notes\"\npath = \"/trips/Travel%20Notes.html\"\n+++\n## Present heading\n## Hidden heading\n")
	write("templates/post.html", `{{ define "post" }}<section id="template-anchor">{{ unsafeHTML .Page.BodyHTML }}</section>{{ end }}`)
	write("content/pages/about.md", `+++
title = "About"
+++
[Heading](@/posts/Travel%20Notes.md#present-heading)
[Template anchor](@/posts/Travel%20Notes.md#template-anchor)
`)
	if code := run(&stdout, &stderr, []string{"check", root}); code != 0 {
		t.Fatalf("check rejected valid anchors: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, "public")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("check must leave the output directory absent, got %v", err)
	}
	if code := run(&stdout, &stderr, []string{"build", root}); code != 0 {
		t.Fatalf("build rejected valid anchors: %s", stderr.String())
	}
	generated, err := os.ReadFile(filepath.Join(root, "public", "about", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated), `href="/trips/Travel%20Notes.html#present-heading"`) {
		t.Fatalf("rendered link did not resolve: %s", generated)
	}

	// The source heading still exists, but this layout no longer emits it.
	write("templates/post.html", `{{ define "post" }}<div id="present-heading"></div><div id="template-anchor"></div>{{ end }}`)
	write("content/_index.md", "+++\ntitle = \"Home\"\n+++\n[Hidden](@/posts/Travel%20Notes.md#hidden-heading)\n")
	stderr.Reset()
	if code := run(&stdout, &stderr, []string{"check", root}); code != 1 ||
		!strings.Contains(stderr.String(), `_index.md: broken internal link "@/posts/Travel%20Notes.md#hidden-heading"`) {
		t.Fatalf("check accepted a fragment omitted by the layout: code=%d, stderr=%s", code, stderr.String())
	}
	if err := checkMigratedSite(root, false); !errors.Is(err, migrate.ErrNonTemplateCheck) {
		t.Fatalf("migration must report a broken fragment as a content error, got %v", err)
	}
}
