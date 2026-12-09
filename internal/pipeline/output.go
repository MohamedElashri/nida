package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func RewriteOutputFiles(siteRoot string, cfg config.SiteConfig, manifest Manifest) error {
	if len(manifest) == 0 {
		return nil
	}

	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return fmt.Errorf("resolve site root: %w", err)
	}

	outputDir, err := safepath.Join(absSiteRoot, cfg.OutputDir)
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
		switch strings.ToLower(filepath.Ext(path)) {
		case ".html", ".htm", ".xhtml", ".shtml":
		default:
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
		rewritten := rewriteHTML(string(data), manifest, config.BasePath(cfg.BaseURL), filepath.ToSlash(rel))
		if rewritten == string(data) {
			return nil
		}

		if err := safepath.WriteFile(outputDir, path, []byte(rewritten)); err != nil {
			return fmt.Errorf("write %q: %w", path, err)
		}

		return nil
	})
}
