package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkBuildTemplateQueries(b *testing.B) {
	for _, scenario := range []struct {
		name      string
		mixedTags bool
	}{
		{name: "CommonTag"},
		{name: "MixedTags", mixedTags: true},
	} {
		b.Run(scenario.name, func(b *testing.B) {
			dir := b.TempDir()
			write := func(name, data string) {
				b.Helper()
				path := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
					b.Fatal(err)
				}
			}
			write("config.toml", `title = "Template query fixture"
base_url = "https://example.com/blog/"
paginate = 40
[[taxonomies]]
name = "tags"
render = false
`)
			write("templates/base.html", `{{ define "base" }}{{ end }}`)
			write("templates/index.html", `{{ define "index" }}{{ range .Pages }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}{{ end }}`)
			write("templates/section.html", `{{ define "section" }}{{ range .Pages }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}{{ end }}`)
			write("templates/page.html", `{{ define "page" }}{{ .Page.BodyHTML }}{{ end }}`)
			write("templates/post.html", `{{ define "post" }}
<article>{{ .Page.BodyHTML }}</article>
{{ with .Index.Neighbors "" .CurrentURL }}
  {{ with .Prev }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
  {{ with .Next }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
{{ end }}
{{ with .Index.Series .Page }}
  {{ with .Prev }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
  {{ with .Next }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
{{ end }}
{{ range .Index.Related .Page 4 }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
{{ with .Index.GetPage .Page.Extra.see_also }}<a href="{{ .URL }}">{{ .Title }}</a>{{ end }}
{{ end }}`)
			write("content/_index.md", "+++\ntitle = \"Home\"\n+++\n")
			const pageCount = 4096
			const pagesPerSection = 128
			for i := range pageCount {
				tag := "journal"
				if scenario.mixedTags && i%4 == 0 {
					tag = "field-notes"
				}
				reference := (i + pageCount/3) % pageCount
				write(
					fmt.Sprintf("content/posts/section-%02d/post-%04d.md", i/pagesPerSection, i),
					fmt.Sprintf(`+++
title = "Post %04d"
tags = ["topic-%02d", "detail-%02d", "%s"]
series = "Series %02d"
see_also = "posts/section-%02d/post-%04d.md"
+++

Some **prose** for page %d.
`, i, i%64, i%83, tag, i%48, reference/pagesPerSection, reference, i),
				)
			}
			opts := commandOptions{siteRoot: dir}
			for b.Loop() {
				if _, err := buildSite(opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
