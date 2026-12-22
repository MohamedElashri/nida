package output

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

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
	if safepath.CleanRelative(cfg.ThemesDir) == "." && cfg.Theme != "" {
		// The site root itself necessarily contains the destination. Protect
		// the actual theme chain when themes live directly under that root.
		chain, err := themes.Chain(absSiteRoot, cfg)
		if err != nil {
			return "", err
		}
		for _, theme := range chain {
			for _, destination := range []string{outputDir, safepath.PublicationStatePath(outputDir)} {
				if pathsOverlap(destination, theme.Dir) {
					return "", fmt.Errorf("publication path %q overlaps theme %q", destination, theme.Name)
				}
			}
		}
	}
	return outputDir, nil
}

func pathsOverlap(a, b string) bool {
	a, b = outputPathKey(a), outputPathKey(b)
	sep := string(filepath.Separator)
	return a == b || strings.HasPrefix(a, b+sep) || strings.HasPrefix(b, a+sep)
}

// PagePath returns the file path a rendered page claims relative to the output root.
func PagePath(route string) (string, error) {
	if route == "" || !strings.HasPrefix(route, "/") {
		return "", fmt.Errorf("route must start with /")
	}

	trimmed := strings.TrimPrefix(route, "/")
	if trimmed == "" {
		return "index.html", nil
	}

	clean := filepath.Clean(trimmed)
	if safepath.Escapes(clean) {
		return "", fmt.Errorf("unsafe route %q", route)
	}

	if strings.HasSuffix(route, "/") {
		return filepath.Join(".", filepath.FromSlash(clean), "index.html"), nil
	}
	return filepath.Join(".", filepath.FromSlash(clean)), nil
}
