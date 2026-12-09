package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

// ErrSassUnavailable means an enabled build step needs a compiler outside Nida.
var ErrSassUnavailable = errors.New("SCSS compilation requires the 'sass' CLI")

// ErrSassDeferred means validation reserved known paths without invoking Sass.
var ErrSassDeferred = errors.New("Sass compilation was deferred")

func emitSCSS(ctx context.Context, siteRoot, staticRoot string, cfg config.SiteConfig, deferSass bool, emit func(string, string, []byte) error) error {
	entryDir := cfg.Pipeline.SCSS.EntryDir
	if entryDir == "" {
		entryDir = "css"
	}
	roots, err := themes.Dirs(siteRoot, cfg, "scss")
	if err != nil {
		return err
	}
	siteSCSS, err := safepath.Join(staticRoot, entryDir)
	if err != nil {
		return err
	}
	roots = append(roots, siteSCSS)
	sources := map[string]string{}
	for _, root := range roots {
		if err := safepath.EnsureNoSymlinkPath(siteRoot, root); err != nil {
			return err
		}
		entries, err := os.ReadDir(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !IsSass(name) || strings.HasPrefix(name, "_") {
				continue
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("refuse non-regular Sass source %q", filepath.Join(root, name))
			}
			rel := path.Join(filepath.ToSlash(entryDir), strings.TrimSuffix(name, filepath.Ext(name))+".css")
			src := filepath.Join(root, name)
			if prev, exists := sources[rel]; exists && filepath.Dir(prev) == root {
				return fmt.Errorf("Sass sources %q and %q produce the same stylesheet %q", prev, src, rel)
			}
			sources[rel] = src
		}
	}
	if len(sources) == 0 {
		return nil
	}
	names := make([]string, 0, len(sources))
	for rel := range sources {
		names = append(names, rel)
	}
	slices.Sort(names)
	if deferSass {
		for _, rel := range names {
			if err := emit(rel, sources[rel], nil); err != nil {
				return err
			}
		}
		return ErrSassDeferred
	}
	sass, err := exec.LookPath("sass")
	if errors.Is(err, exec.ErrNotFound) {
		return ErrSassUnavailable
	}
	if err != nil {
		return fmt.Errorf("find Sass compiler: %w", err)
	}
	for _, rel := range names {
		src := sources[rel]
		cmd := exec.CommandContext(ctx, sass, "--no-source-map", "--style=compressed", src)
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("compile %q: %w", src, err)
		}
		if err := emit(rel, src, data); err != nil {
			return err
		}
	}
	return nil
}
