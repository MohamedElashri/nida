package output

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/gofrs/flock"
)

// Publish builds a replacement tree on the output filesystem. The lock is
// released by the OS if the process exits, and the next publisher can recover
// either side of an interrupted promotion.
func Publish(siteRoot string, cfg config.SiteConfig, configPath string, generate func(*Plan, string) error) error {
	absRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return err
	}
	target, err := publicationDestination(absRoot, cfg, configPath)
	if err != nil {
		return err
	}
	out, err := filepath.Rel(absRoot, target)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	state := safepath.PublicationStatePath(out)
	lockPath := filepath.Join(absRoot, state, "lock")
	if err := safepath.EnsureNoSymlinkPath(absRoot, lockPath); err != nil {
		return err
	}
	if err := root.MkdirAll(state, 0o700); err != nil {
		return err
	}
	lockFile := filepath.Join(state, "lock")
	if err := preparePublicationLock(root, lockFile); err != nil {
		return err
	}
	lock := flock.New(lockPath, flock.SetFlag(os.O_RDWR))
	defer lock.Close()
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock output directory %q: %w", target, err)
	}
	if !locked {
		return fmt.Errorf("another build is publishing %q", target)
	}

	if err := claimPublicationState(root, state); err != nil {
		return err
	}
	previous := filepath.Join(state, "previous")
	next := filepath.Join(state, "next")
	if err := recoverPublication(root, out, previous); err != nil {
		return err
	}
	if err := root.RemoveAll(next); err != nil {
		return fmt.Errorf("discard incomplete output: %w", err)
	}
	if err := root.Mkdir(next, 0o755); err != nil {
		return err
	}
	defer root.RemoveAll(next)
	stage, err := root.OpenRoot(next)
	if err != nil {
		return err
	}
	plan := NewPlan(stage)
	buildErr := plan.addPublicationMarker(cfg)
	if buildErr == nil {
		buildErr = generate(plan, next)
	}
	closeErr := stage.Close()
	if err := errors.Join(buildErr, closeErr); err != nil {
		return err
	}
	hadPrevious, err := directoryExists(root, out)
	if err != nil {
		return err
	}
	if hadPrevious {
		if err := root.Rename(out, previous); err != nil {
			return fmt.Errorf("set aside previous output: %w", err)
		}
	}
	if err := root.Rename(next, out); err != nil {
		return errors.Join(fmt.Errorf("publish output: %w", err), recoverPublication(root, out, previous))
	}
	// Publication has committed. An old tree that is still in use can be
	// cleaned up by the next build when no readers have it open.
	_ = root.RemoveAll(previous)
	return nil
}

// CanServePublished checks that existing output was published for the
// same base URL and visibility settings as this preview.
func CanServePublished(siteRoot, outputDir string, cfg config.SiteConfig) bool {
	return safepath.PublishedOutputMarker(siteRoot, outputDir) == previewMarker(cfg)
}

func previewMarker(cfg config.SiteConfig) string {
	settings := fmt.Sprintf("%q %t %t", cfg.BaseURL, cfg.Drafts, cfg.Future)
	return safepath.PublicationMarker + fmt.Sprintf("%x\n", sha256.Sum256([]byte(settings)))
}

func claimPublicationState(root *os.Root, state string) error {
	marker := filepath.Join(state, "owner")
	info, err := root.Lstat(marker)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() != int64(len(safepath.PublicationMarker)) {
			return fmt.Errorf("unrecognized publication state %q", state)
		}
		data, err := root.ReadFile(marker)
		if err != nil {
			return err
		}
		if string(data) != safepath.PublicationMarker {
			return fmt.Errorf("unrecognized publication state %q", state)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(state))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "lock" && entry.Name() != "owner.pending" {
			return fmt.Errorf("unrecognized publication state %q", state)
		}
	}
	pending := filepath.Join(state, "owner.pending")
	if err := root.Remove(pending); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := root.WriteFile(pending, []byte(safepath.PublicationMarker), 0o600); err != nil {
		return err
	}
	return root.Rename(pending, marker)
}

func reservedPublicationPath(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.HasPrefix(strings.ToLower(part), safepath.PublicationStatePrefix) {
			return true
		}
	}
	return false
}

// The publication journal is reserved separately from the output tree.
// Check both before allowing recovery to move or discard either directory.
func publicationDestination(siteRoot string, cfg config.SiteConfig, configPath string) (string, error) {
	target, err := outputDirectory(siteRoot, cfg)
	if err != nil {
		return "", err
	}
	state := safepath.PublicationStatePath(target)
	absRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return "", err
	}
	if err := safepath.EnsureNoSymlinkPath(absRoot, state); err != nil {
		return "", err
	}
	canonicalParent, err := filepath.EvalSymlinks(filepath.Dir(state))
	if os.IsNotExist(err) {
		canonicalParent = filepath.Dir(state)
	} else if err != nil {
		return "", fmt.Errorf("resolve publication parent: %w", err)
	}
	canonicalState := filepath.Join(canonicalParent, filepath.Base(state))
	insideState := func(candidate, state string) bool {
		rel, err := filepath.Rel(strings.ToLower(state), strings.ToLower(candidate))
		return err == nil && !safepath.Escapes(rel)
	}
	for _, source := range []struct{ field, path string }{
		{"content_dir", cfg.ContentDir}, {"template_dir", cfg.TemplateDir},
		{"static_dir", cfg.StaticDir}, {"themes_dir", cfg.ThemesDir}, {"data_dir", cfg.DataDir},
	} {
		candidate, err := safepath.Join(absRoot, source.path)
		if err != nil {
			return "", err
		}
		canonical, canonicalErr := filepath.EvalSymlinks(candidate)
		if insideState(candidate, state) || (canonicalErr == nil && insideState(canonical, canonicalState)) {
			return "", fmt.Errorf("%s %q overlaps publication state %q", source.field, source.path, state)
		}
	}
	if configPath != "" {
		configPath, err = filepath.Abs(configPath)
		if err != nil {
			return "", err
		}
		canonicalConfig, err := filepath.EvalSymlinks(configPath)
		if err != nil {
			return "", fmt.Errorf("resolve selected config: %w", err)
		}

		if insideState(configPath, state) || insideState(canonicalConfig, canonicalState) {
			return "", fmt.Errorf("selected config %q overlaps publication state %q", configPath, state)
		}
	}
	return target, nil
}

func preparePublicationLock(root *os.Root, path string) error {
	file, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return file.Close()
	}
	if !os.IsExist(err) {
		return err
	}
	info, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("publication lock %q must be a regular file", path)
	}
	return nil
}

func recoverPublication(root *os.Root, out, previous string) error {
	hasBackup, err := directoryExists(root, previous)
	if err != nil || !hasBackup {
		return err
	}
	hasOutput, err := directoryExists(root, out)
	if err != nil {
		return err
	}
	if hasOutput {
		// The replacement already reached its final path before interruption.
		return root.RemoveAll(previous)
	}
	if err := root.Rename(previous, out); err != nil {
		return fmt.Errorf("restore previous output from %q: %w", previous, err)
	}
	return nil
}

func directoryExists(root *os.Root, path string) (bool, error) {
	info, err := root.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("output path %q must be a directory", path)
	}
	return true, nil
}
