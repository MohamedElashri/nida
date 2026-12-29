package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
)

type Options struct {
	SiteRoot     string
	OutputDir    string
	ConfigPath   string
	PollInterval time.Duration
	OnReady      func()
	OnChange     func([]string)
	OnError      func(error)
}

type fileState struct {
	size    int64
	modTime time.Time
	info    os.FileInfo
}

func Run(ctx context.Context, opts Options) error {
	if opts.OnChange == nil {
		return fmt.Errorf("watcher OnChange callback is required")
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = time.Second
	}

	if configPath := opts.ConfigPath; configPath != "" {
		siteRoot, err := filepath.Abs(opts.SiteRoot)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(configPath) {
			configPath = filepath.Join(siteRoot, configPath)
		}
		location := configWatchLocation(siteRoot, configPath)
		previous, err := configFileState(configPath)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(ctx)
		var mu sync.Mutex
		onChange := opts.OnChange
		opts.OnChange = func(paths []string) {
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() == nil {
				onChange(paths)
			}
		}
		if onError := opts.OnError; onError != nil {
			opts.OnError = func(err error) {
				mu.Lock()
				defer mu.Unlock()
				if ctx.Err() == nil {
					onError(err)
				}
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			watchConfig(ctx, opts, siteRoot, configPath, previous, location)
		}()
		defer func() {
			cancel()
			<-done
		}()
		return runSiteWatcher(ctx, opts, runEventWatcher)
	}
	return runSiteWatcher(ctx, opts, runEventWatcher)
}

var errEventOverflow = errors.New("filesystem event queue overflowed, switching to polling")

func runSiteWatcher(ctx context.Context, opts Options, runEvents func(context.Context, Options) error) error {
	onReady := opts.OnReady
	ready := false
	opts.OnReady = func() {
		if !ready {
			ready = true
			if onReady != nil {
				onReady()
			}
		}
	}
	err := runEvents(ctx, opts)
	if err == nil || ctx.Err() != nil {
		return nil
	}
	if ready || errors.Is(err, errEventOverflow) {
		if opts.OnError != nil {
			if !errors.Is(err, errEventOverflow) {
				err = fmt.Errorf("filesystem event watcher failed, switching to polling: %w", err)
			}
			opts.OnError(err)
		}
		notifyReady := opts.OnReady
		opts.OnReady = func() {
			notifyReady()
			// Polling has taken its initial snapshot. Rebuild to catch the
			// changes that occurred before that snapshot, including any
			// events still waiting to be delivered when the backend failed.
			if ctx.Err() == nil {
				opts.OnChange([]string{"."})
			}
		}
	}
	return runPollingWatcher(ctx, opts)
}

type configLocation struct {
	path     string
	separate bool
}

// configWatchLocation resolves the selected config and records whether its
// edits can occur outside the site watcher. Comparing locations also detects
// a symlink retargeted outside the site to a different file inside it.
func configWatchLocation(siteRoot, configPath string) configLocation {
	rel, err := filepath.Rel(siteRoot, configPath)
	if err != nil || safepath.Escapes(rel) || shouldSkipPath(configPath, "") {
		return configLocation{path: configPath, separate: true}
	}
	realSite, err := filepath.EvalSymlinks(siteRoot)
	if err != nil {
		return configLocation{path: configPath}
	}
	realConfig, err := filepath.EvalSymlinks(configPath)
	if err != nil {
		return configLocation{path: filepath.Join(realSite, rel)}
	}
	realRel, err := filepath.Rel(realSite, realConfig)
	return configLocation{
		path:     realConfig,
		separate: err != nil || safepath.Escapes(realRel) || shouldSkipPath(realConfig, ""),
	}
}

func configFileState(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return info, err
}

func watchConfig(ctx context.Context, opts Options, siteRoot, path string, previous os.FileInfo, location configLocation) {
	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			current, err := configFileState(path)
			if err != nil {
				if opts.OnError != nil {
					opts.OnError(err)
				}
				continue
			}
			if previous != nil && current != nil &&
				os.SameFile(previous, current) &&
				previous.ModTime().Equal(current.ModTime()) && previous.Size() == current.Size() {
				continue
			}
			if previous == nil && current == nil {
				continue
			}
			nextLocation := configWatchLocation(siteRoot, path)
			if location.separate || nextLocation.separate || location.path != nextLocation.path {
				opts.OnChange([]string{path})
			}
			location = nextLocation
			previous = current
		}
	}
}

func runPollingWatcher(ctx context.Context, opts Options) error {
	if ctx.Err() != nil {
		return nil
	}
	previous, err := snapshot(opts.SiteRoot, opts.OutputDir)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}

	if opts.OnReady != nil {
		opts.OnReady()
	}

	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			current, err := snapshot(opts.SiteRoot, opts.OutputDir)
			if err != nil {
				if opts.OnError != nil {
					opts.OnError(err)
					continue
				}
				return err
			}

			changed := diff(previous, current)
			if len(changed) > 0 {
				opts.OnChange(changed)
				previous = current
			}
		}
	}
}

func snapshot(siteRoot, outputDir string) (map[string]fileState, error) {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}
	absOutputDir, err := resolveOutputRoot(absSiteRoot, outputDir)
	if err != nil {
		return nil, err
	}

	files := make(map[string]fileState)
	err = filepath.WalkDir(absSiteRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if shouldSkipPath(path, absOutputDir) {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if walkErr != nil {
			return nil
		}

		if d.IsDir() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(absSiteRoot, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = fileState{
			size:    info.Size(),
			modTime: info.ModTime().UTC(),
			info:    info,
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("watch snapshot for %q: %w", siteRoot, err)
	}

	return files, nil
}

func resolveOutputRoot(absSiteRoot, outputDir string) (string, error) {
	if strings.TrimSpace(outputDir) == "" {
		return "", nil
	}

	absOutputDir, err := safepath.Join(absSiteRoot, outputDir)
	if err != nil {
		return "", fmt.Errorf("resolve output dir %q: %w", outputDir, err)
	}
	if err := safepath.EnsureNoSymlinkPath(absSiteRoot, absOutputDir); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("check output dir %q: %w", outputDir, err)
	}
	return absOutputDir, nil
}

func shouldSkipPath(path, outputDir string) bool {
	cleanPath := filepath.Clean(path)
	if strings.EqualFold(filepath.Base(cleanPath), safepath.PublicationLockPath) {
		return true
	}
	if outputDir != "" {
		state := safepath.PublicationStatePath(outputDir)
		for _, generated := range []string{outputDir, state, safepath.PublicationTargetLock(outputDir), safepath.PublicationPreviewLock(outputDir)} {
			if cleanPath == generated || strings.HasPrefix(cleanPath, generated+string(filepath.Separator)) {
				return true
			}
		}
	}

	parts := strings.Split(cleanPath, string(filepath.Separator))
	for _, part := range parts {
		switch part {
		case ".git", ".hg", ".svn":
			return true
		}
	}

	return false
}

func diff(previous, current map[string]fileState) []string {
	changed := make([]string, 0)

	for path, state := range current {
		prev, ok := previous[path]
		if !ok || prev.size != state.size || !prev.modTime.Equal(state.modTime) ||
			(prev.info != nil && state.info != nil && !os.SameFile(prev.info, state.info)) {
			changed = append(changed, path)
		}
	}
	for path := range previous {
		if _, ok := current[path]; !ok {
			changed = append(changed, path)
		}
	}

	sort.Strings(changed)
	return changed
}
