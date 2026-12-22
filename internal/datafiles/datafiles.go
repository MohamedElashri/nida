// Package datafiles loads structured data from the data directory for use
// in templates as .Data.
package datafiles

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

// Load reads TOML, JSON, and YAML files from each theme's data_dir and then
// the site's; data/team/core.json becomes .Data.team.core.
func Load(siteRoot string, cfg config.SiteConfig) (map[string]any, error) {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}
	roots, err := themes.Dirs(absSiteRoot, cfg, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	siteData, err := safepath.Join(absSiteRoot, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	roots = append(roots, siteData)
	output, err := safepath.Join(absSiteRoot, cfg.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve output dir: %w", err)
	}

	data := map[string]any{}
	for _, root := range roots {
		if err := loadDir(absSiteRoot, output, root, data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func loadDir(siteRoot, output, path string, data map[string]any) error {
	root, err := safepath.OpenDirectory(siteRoot, path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open data directory %q: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if strings.HasPrefix(d.Name(), ".") && rel != "." {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		file := filepath.Join(path, filepath.FromSlash(rel))
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refuse data symlink %q", file)
		}
		if d.IsDir() {
			if path == siteRoot && rel != "." && safepath.IsGeneratedPublicationDir(siteRoot, output, file) {
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext != ".toml" && ext != ".json" && ext != ".yaml" && ext != ".yml" {
			return nil
		}

		raw, err := safepath.ReadFileAt(root, filepath.FromSlash(rel))
		if err != nil {
			return fmt.Errorf("read data file %q: %w", file, err)
		}
		var value any
		switch ext {
		case ".toml":
			var table map[string]any
			err = toml.Unmarshal(raw, &table)
			value = table
		case ".json":
			err = json.Unmarshal(raw, &value)
		default:
			err = yaml.Unmarshal(raw, &value)
		}
		if err != nil {
			return fmt.Errorf("parse data file %q: %w", file, err)
		}

		keys := strings.Split(strings.TrimSuffix(rel, filepath.Ext(rel)), "/")
		target := data
		for _, key := range keys[:len(keys)-1] {
			next, ok := target[key].(map[string]any)
			if !ok {
				next = map[string]any{}
				target[key] = next
			}
			target = next
		}
		target[keys[len(keys)-1]] = value
		return nil
	})
}
