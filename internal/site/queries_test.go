package site

import (
	"slices"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
)

func TestRelatedRankingAndLimits(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Taxonomies = []config.TaxonomyConfig{{Name: "tags"}, {Name: "categories"}}
	pages := []content.Page{
		{RelativePath: "current.md", Slug: "current", Extra: map[string]any{"tags": []string{"journal", "go"}}},
		{RelativePath: "repeated.md", Slug: "repeated", Extra: map[string]any{"tags": []string{"journal", "go", "go"}}},
		{RelativePath: "newer.md", Slug: "newer", Date: mustDate(t, "2024-01-02T00:00:00Z"),
			Extra: map[string]any{"tags": []string{"journal", "go"}, "categories": "release"}},
		{RelativePath: "topic.md", Slug: "topic", Date: mustDate(t, "2024-01-03T00:00:00Z"),
			Extra: map[string]any{"tags": []string{"journal", "go"}}},
		{RelativePath: "category.md", Slug: "category", Extra: map[string]any{"tags": "journal", "categories": "go"}},
		{RelativePath: "universal.md", Slug: "universal", Extra: map[string]any{"tags": "journal"}},
	}
	index, _, err := BuildIndex(pages, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	query := content.Page{
		RelativePath: "current.md",
		Extra:        map[string]any{"tags": []string{"Journal", "Go", "GO"}, "categories": "release"},
	}
	all := []string{"newer", "repeated", "topic", "category", "universal"}
	for _, test := range []struct {
		limit int
		want  []string
	}{
		{0, all},
		{-1, all},
		{2, all[:2]},
		{20, all},
	} {
		var got []string
		for _, page := range index.Related(query, test.limit) {
			got = append(got, page.Slug)
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("Related(limit=%d) = %v, want %v", test.limit, got, test.want)
		}
	}
	if got := index.Related(content.Page{}, 2); got != nil {
		t.Fatalf("Related with no terms = %v, want nil", got)
	}
	if got := index.Related(content.Page{Extra: map[string]any{"tags": "unknown"}}, 2); got == nil || len(got) != 0 {
		t.Fatalf("Related with no matches = %#v, want a non-nil empty slice", got)
	}
}

func TestRelatedRepeatedTermIsNotUniversal(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Taxonomies = []config.TaxonomyConfig{{Name: "tags"}}
	pages := []content.Page{
		{RelativePath: "a.md", Slug: "a", Extra: map[string]any{"tags": []string{"topic", "topic"}}},
		{RelativePath: "b.md", Slug: "b"},
	}
	index, _, err := BuildIndex(pages, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	query := content.Page{Extra: map[string]any{"tags": "topic"}}
	if got := index.Related(query, 0); len(got) != 1 || got[0].Slug != "a" {
		t.Fatalf("unexpected related pages: %v", got)
	}
}

func TestIndexLookupsShareBuildState(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Taxonomies = []config.TaxonomyConfig{{Name: "tags"}}
	pages := []content.Page{
		{RelativePath: "guide.md", Slug: "guide", Path: "/flat/", Title: "A", Weight: 1, Extra: map[string]any{"series": "ς", "tags": "shared"}},
		{RelativePath: "guide.md/index.md", Slug: "bundle", Path: "/bundle/", Title: "B", Weight: 2,
			Date: mustDate(t, "2024-01-02T00:00:00Z"), Extra: map[string]any{"series": []string{"Σ"}, "tags": "shared"}},
		{RelativePath: "notes/guide.md", Slug: "notes", SectionPath: "notes", Title: "C", Extra: map[string]any{"series": "some other series"}},
	}
	index, _, err := BuildIndex(pages, []content.Section{{Title: "Home"}, {SectionPath: "notes", Title: "Notes", Weight: 3}}, cfg)
	if err != nil {
		t.Fatal(err)
	}

	for range 8 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			page := index.GetPage(" @/guide.md ")
			if page == nil || page.Slug != "bundle" {
				t.Fatalf("expected the first page matching the bundle alias, got %+v", page)
			}
			series := index.Series(*page)
			if series == nil || series.Name != "Σ" || series.Position != 2 || len(series.Pages) != 2 ||
				series.Prev == nil || series.Prev.Slug != "guide" || series.Next != nil {
				t.Fatalf("unexpected series position: %+v", series)
			}
			if related := index.Related(*page, 1); len(related) != 1 || related[0].Slug != "guide" {
				t.Fatalf("unexpected related pages: %v", related)
			}
			n := index.Neighbors("/", "/bundle/")
			if n.Prev == nil || n.Prev.URL != "/flat/" || n.Next == nil || n.Next.URL != "/notes/" {
				t.Fatalf("unexpected neighbors in root: %+v", n)
			}
			if nav := index.Nav("/notes/"); len(nav) != 1 || nav[0].URL != "/notes/notes/" {
				t.Fatalf("unexpected notes entries: %v", nav)
			}
			if n := index.Neighbors("notes", "/notes/notes/"); n.Prev != nil || n.Next != nil {
				t.Fatalf("unexpected neighbors in notes: %+v", n)
			}
		})
	}
}
