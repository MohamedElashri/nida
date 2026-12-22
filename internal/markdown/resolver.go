package markdown

import (
	"net/url"
	"strings"

	"github.com/MohamedElashri/nida/internal/route"
)

// PathLookup maps content relative paths (e.g. "posts/hello.md") to resolved URLs (e.g. "/posts/hello/").
type PathLookup map[string]string

// resolveInternalPath resolves a Zola-style @/ path to a URL using the provided lookup.
// If the path does not start with @/, or if the path is not found, the original path is returned.
func resolveInternalPath(path string, lookup PathLookup) string {
	if resolved, ok := lookup.Resolve(path); ok {
		return resolved
	}
	return path
}

// Resolve finds the escaped target of an @/ content reference.
func (lookup PathLookup) Resolve(path string) (string, bool) {
	reference, internal := strings.CutPrefix(path, "@/")
	if !internal {
		return "", false
	}
	relative, suffix := route.SplitSuffix(reference)
	if decoded, err := url.PathUnescape(relative); err == nil && decoded != relative {
		if target, found := lookup.contentPath(decoded); found {
			return route.EscapePath(target) + suffix, true
		}
	}
	// Literal paths also work in Markdown's angle-bracket destinations.
	target, found := lookup.contentPath(relative)
	if !found {
		return "", false
	}
	return route.EscapePath(target) + suffix, true
}

func (lookup PathLookup) contentPath(relative string) (string, bool) {
	if target, found := lookup[relative]; found {
		return target, true
	}
	target, found := lookup[strings.TrimSuffix(relative, ".md")]
	return target, found
}

// resolveWithBasePath resolves an @/ path and prefixes the base_url path.
func resolveWithBasePath(destination string, lookup PathLookup, basePath string) string {
	resolved := resolveInternalPath(destination, lookup)
	if resolved == destination || !strings.HasPrefix(destination, "@/") {
		return resolved
	}
	return basePath + resolved
}
