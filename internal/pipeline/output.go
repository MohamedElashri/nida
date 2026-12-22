package pipeline

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/safepath"
)

// HTMLRewriter returns a function safe to use concurrently on output files.
// It returns nil when there are no asset references to rewrite.
func HTMLRewriter(baseURL string, manifest Manifest) func(path, source string) string {
	rewrite := htmlRewriter(baseURL, manifest, true)
	if rewrite == nil {
		return nil
	}
	return func(path, source string) string {
		if isHTMLFile(path) {
			return rewrite(path, source)
		}
		return source
	}
}

// HTMLFragmentRewriter fingerprints markup embedded in a feed. Relative
// references are resolved from the article's decoded route.
func HTMLFragmentRewriter(baseURL string, manifest Manifest) func(route, source string) string {
	return htmlRewriter(baseURL, manifest, false)
}

func htmlRewriter(baseURL string, manifest Manifest, useDocumentBase bool) func(path, source string) string {
	if len(manifest) == 0 {
		return nil
	}
	site, err := url.Parse(baseURL)
	if err != nil {
		return nil
	}
	return func(path, source string) string {
		return rewriteHTML(source, manifest, site, path, useDocumentBase)
	}
}

// RewriteStagedHTML rewrites static HTML already copied into the staging tree.
// Rendered pages are still in memory and use the same rewrite before writing.
func RewriteStagedHTML(siteRoot, stage string, rewrite func(path, source string) string) error {
	if rewrite == nil {
		return nil
	}

	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return fmt.Errorf("resolve site root: %w", err)
	}

	outputDir, err := safepath.Join(absSiteRoot, stage)
	if err != nil {
		return fmt.Errorf("resolve output dir: %w", err)
	}

	return filepath.WalkDir(outputDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !isHTMLFile(path) {
			return nil
		}

		data, err := safepath.ReadFile(outputDir, path)
		if err != nil {
			return fmt.Errorf("read %q: %w", path, err)
		}

		rel, err := filepath.Rel(outputDir, path)
		if err != nil {
			return err
		}
		source := string(data)
		rewritten := rewrite(filepath.ToSlash(rel), source)
		if rewritten == source {
			return nil
		}

		if err := safepath.WriteFile(outputDir, path, []byte(rewritten)); err != nil {
			return fmt.Errorf("write %q: %w", path, err)
		}

		return nil
	})
}

func isHTMLFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".xhtml", ".shtml":
		return true
	default:
		return false
	}
}
