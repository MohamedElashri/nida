package output

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/parallel"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/safepath"
)

type Artifact struct {
	Path string
	// Name describes the artifact in conflict errors; it defaults to
	// "artifact" and the path.
	Name string
}

func WriteSite(siteRoot string, cfg config.SiteConfig, pages []render.Page) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}

	if err := cleanOutputDir(outputDir); err != nil {
		return err
	}

	return WritePages(siteRoot, cfg, pages)
}

func WritePages(siteRoot string, cfg config.SiteConfig, pages []render.Page) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}

	sorted := append([]render.Page(nil), pages...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].URL < sorted[j].URL
	})

	// Pages map to distinct files, so they can be written concurrently.
	_, err = parallel.Map(sorted, func(page render.Page) (struct{}, error) {
		targetPath, err := pagePath(outputDir, page.URL)
		if err != nil {
			return struct{}{}, fmt.Errorf("resolve output path for %q: %w", page.URL, err)
		}
		if err := safepath.EnsureNoSymlinkPath(outputDir, targetPath); err != nil {
			return struct{}{}, fmt.Errorf("check output path for %q: %w", page.URL, err)
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return struct{}{}, fmt.Errorf("create output directory for %q: %w", targetPath, err)
		}
		if err := os.WriteFile(targetPath, []byte(page.Content), 0o644); err != nil {
			return struct{}{}, fmt.Errorf("write rendered page %q: %w", targetPath, err)
		}
		return struct{}{}, nil
	})
	return err
}

func RemovePages(siteRoot string, cfg config.SiteConfig, routes []string) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}

	for _, route := range routes {
		targetPath, err := pagePath(outputDir, route)
		if err != nil {
			return fmt.Errorf("resolve output path for %q: %w", route, err)
		}
		if err := safepath.EnsureNoSymlinkPath(outputDir, targetPath); err != nil {
			return fmt.Errorf("check output path for %q: %w", route, err)
		}
		if err := os.Remove(targetPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove rendered page %q: %w", targetPath, err)
		}
		if err := removeEmptyParents(outputDir, targetPath); err != nil {
			return err
		}
	}

	return nil
}

// removeEmptyParents removes directories emptied by a page removal, so the
// dev server returns 404 instead of a directory listing.
func removeEmptyParents(outputDir, removedPath string) error {
	dir := filepath.Clean(filepath.Dir(removedPath))
	for dir != outputDir {
		rel, err := filepath.Rel(outputDir, dir)
		if err != nil || safepath.Escapes(rel) {
			return fmt.Errorf("refuse to remove directory %q outside output root %q", dir, outputDir)
		}

		err = os.Remove(dir)
		switch {
		case err == nil:
		case os.IsNotExist(err), errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EEXIST):
			return nil
		default:
			return fmt.Errorf("remove empty directory %q: %w", dir, err)
		}

		dir = filepath.Dir(dir)
	}
	return nil
}

func RemoveFile(siteRoot string, cfg config.SiteConfig, relativePath string) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}
	if relativePath == "" {
		return fmt.Errorf("relative output path is required")
	}

	targetPath, err := safepath.Join(outputDir, relativePath)
	if err != nil {
		return fmt.Errorf("resolve output path for %q: %w", relativePath, err)
	}
	if err := safepath.EnsureNoSymlinkPath(outputDir, targetPath); err != nil {
		return fmt.Errorf("check output path for %q: %w", relativePath, err)
	}
	if err := os.Remove(targetPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove output file %q: %w", targetPath, err)
	}
	return nil
}

func WriteFile(siteRoot string, cfg config.SiteConfig, relativePath string, content []byte) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}

	if relativePath == "" {
		return fmt.Errorf("relative output path is required")
	}

	targetPath, err := safepath.Join(outputDir, relativePath)
	if err != nil {
		return fmt.Errorf("resolve output path for %q: %w", relativePath, err)
	}
	if err := safepath.EnsureNoSymlinkPath(outputDir, targetPath); err != nil {
		return fmt.Errorf("check output path for %q: %w", relativePath, err)
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return fmt.Errorf("create output directory for %q: %w", targetPath, err)
	}
	if err := os.WriteFile(targetPath, content, 0o644); err != nil {
		return fmt.Errorf("write output file %q: %w", targetPath, err)
	}
	return nil
}

func ValidateWritePlan(siteRoot string, cfg config.SiteConfig, pages []render.Page, artifacts []Artifact) error {
	outputDir, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return err
	}

	seen := make(map[string]string)
	for _, page := range pages {
		targetPath, err := pagePath(outputDir, page.URL)
		if err != nil {
			return fmt.Errorf("resolve output path for %q: %w", page.URL, err)
		}
		if existing, ok := seen[targetPath]; ok {
			return fmt.Errorf("output path conflict for %q between %s and page %q", targetPath, existing, page.URL)
		}
		seen[targetPath] = fmt.Sprintf("page %q", page.URL)
	}

	for _, artifact := range artifacts {
		if artifact.Path == "" {
			return fmt.Errorf("artifact output path is required")
		}
		targetPath, err := safepath.Join(outputDir, artifact.Path)
		if err != nil {
			return fmt.Errorf("resolve artifact output path for %q: %w", artifact.Path, err)
		}
		name := artifact.Name
		if name == "" {
			name = fmt.Sprintf("artifact %q", artifact.Path)
		}
		if existing, ok := seen[targetPath]; ok {
			return fmt.Errorf("output path conflict for %q between %s and %s", targetPath, existing, name)
		}
		seen[targetPath] = name
	}

	return nil
}

func outputDirectory(siteRoot string, cfg config.SiteConfig) (string, error) {
	if err := safepath.ValidateRelative("output directory", cfg.OutputDir, false); err != nil {
		return "", err
	}
	if reservedPublicationPath(cfg.OutputDir) {
		return "", fmt.Errorf("output directory %q overlaps publication state", cfg.OutputDir)
	}
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return "", fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}
	outputDir, err := safepath.Join(absSiteRoot, cfg.OutputDir)
	if err != nil {
		return "", fmt.Errorf("resolve output directory %q: %w", cfg.OutputDir, err)
	}
	if err := safepath.EnsureNoSymlinkPath(absSiteRoot, outputDir); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("check output directory %q: %w", cfg.OutputDir, err)
	}
	if info, err := os.Lstat(outputDir); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("output path %q must be a directory", outputDir)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return outputDir, nil
}

func cleanOutputDir(outputDir string) error {
	if outputDir == "" || outputDir == string(filepath.Separator) {
		return fmt.Errorf("refuse to clean unsafe output directory %q", outputDir)
	}
	if err := os.RemoveAll(outputDir); err != nil {
		return fmt.Errorf("clean output directory %q: %w", outputDir, err)
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("recreate output directory %q: %w", outputDir, err)
	}
	return nil
}

func pagePath(outputDir, route string) (string, error) {
	if route == "" || !strings.HasPrefix(route, "/") {
		return "", fmt.Errorf("route must start with /")
	}

	trimmed := strings.TrimPrefix(route, "/")
	if trimmed == "" {
		return filepath.Join(outputDir, "index.html"), nil
	}

	clean := filepath.Clean(trimmed)
	if safepath.Escapes(clean) {
		return "", fmt.Errorf("unsafe route %q", route)
	}

	if strings.HasSuffix(route, "/") {
		return filepath.Join(outputDir, filepath.FromSlash(clean), "index.html"), nil
	}
	return filepath.Join(outputDir, filepath.FromSlash(clean)), nil
}
