package output

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/pelletier/go-toml/v2"
)

// ErrPublicationBusy indicates that another build holds a publication lock.
var ErrPublicationBusy = errors.New("another build is publishing")

// Publish builds a replacement tree on the output filesystem. The site lock
// serializes overlap checks, and the journal lock serializes publishers that
// share the same target. The OS releases both locks on exit.
func Publish(siteRoot string, cfg config.SiteConfig, configPath string, generate func(*Plan, string) error) error {
	return PublishWithNotification(siteRoot, cfg, configPath, generate, nil)
}

// PublishWithNotification reports the new marker after promotion and before
// preview readers can open the new tree. notify must not wait on a reader.
func PublishWithNotification(siteRoot string, cfg config.SiteConfig, configPath string, generate func(*Plan, string) error, notify func(string)) (publishErr error) {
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
	if err := rejectOverlappingPublications(absRoot, target, overlapChecks{activeLocks: true}); err != nil {
		return err
	}

	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	siteLock, err := lockPublication(root, safepath.PublicationLockPath, absRoot, false)
	if err != nil {
		return err
	}
	defer func() { publishErr = errors.Join(publishErr, siteLock.close(true)) }()

	if err := root.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return err
	}
	targetLock, err := lockPublication(root, safepath.PublicationTargetLock(out), target, true)
	if err != nil {
		return err
	}
	defer func() { publishErr = errors.Join(publishErr, targetLock.close(true)) }()
	state := safepath.PublicationStatePath(out)
	_, stateErr := root.Lstat(state)
	if stateErr != nil && !os.IsNotExist(stateErr) {
		return stateErr
	}
	hadJournal := stateErr == nil
	// An older build may still hold the lock in an existing journal.
	legacyLock, err := tryPublicationLock(root, filepath.Join(state, "lock"), false, false)
	if err == nil {
		if legacyLock == nil {
			return fmt.Errorf("%w %q", ErrPublicationBusy, target)
		}
		defer func() { _ = legacyLock.close(false) }()
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := rejectOverlappingPublications(absRoot, target, overlapChecks{activeLocks: true, descendants: true}); err != nil {
		return err
	}
	if err := protectRootLayoutOutput(absRoot, target, cfg); err != nil {
		return err
	}
	if err := root.MkdirAll(state, 0o700); err != nil {
		return err
	}
	if err := claimPublicationState(root, state); err != nil {
		return err
	}

	previous := filepath.Join(state, "previous")
	next := filepath.Join(state, "next")
	snapshotPath := safepath.PublicationPreviewLock(out)
	snapshot, err := waitPublicationLock(context.Background(), root, snapshotPath, false)
	if err != nil {
		return fmt.Errorf("lock output snapshot %q for recovery: %w", target, err)
	}
	if err := errors.Join(recoverPublication(root, out, previous), snapshot.close(true)); err != nil {
		return err
	}
	if err := root.RemoveAll(next); err != nil {
		return fmt.Errorf("discard incomplete output: %w", err)
	}
	promoted := false
	defer func() {
		if err := root.RemoveAll(next); err != nil {
			publishErr = errors.Join(publishErr, err)
			return
		}
		// A recovered legacy tree still relies on its journal to prove ownership.
		if _, err := root.Lstat(previous); os.IsNotExist(err) && (promoted || !hadJournal) {
			publishErr = errors.Join(publishErr, cleanPublicationState(root, state))
		}
	}()
	if err := root.Mkdir(next, 0o755); err != nil {
		return err
	}
	stage, err := root.OpenRoot(next)
	if err != nil {
		return err
	}
	plan := NewPlan(stage)
	marker := PreviewMarker(absRoot, cfg)
	buildErr := plan.addPublicationMarker(marker)
	if buildErr == nil {
		buildErr = generate(plan, next)
	}
	closeErr := stage.Close()
	if err := errors.Join(buildErr, closeErr); err != nil {
		return err
	}
	if err := protectRootLayoutOutput(absRoot, target, cfg); err != nil {
		return err
	}
	if err := rejectOverlappingPublications(absRoot, target, overlapChecks{activeLocks: true, descendants: true}); err != nil {
		return err
	}
	snapshot, err = waitPublicationLock(context.Background(), root, snapshotPath, false)
	if err != nil {
		return fmt.Errorf("lock output snapshot %q for promotion: %w", target, err)
	}
	defer func() { publishErr = errors.Join(publishErr, snapshot.close(true)) }()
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
	promoted = true
	if notify != nil {
		notify(marker)
	}
	// Publication has committed. An old tree that is still in use can be
	// cleaned up by the next build when no readers have it open.
	_ = root.RemoveAll(previous)
	return nil
}

func cleanPublicationState(root *os.Root, state string) error {
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(state))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "owner", "owner.pending", "lock", "preview.lock", "image-variants", "image-variants.next":
			if entry.Type().IsRegular() {
				continue
			}
		}
		return fmt.Errorf("preserved unexpected publication state %q", filepath.Join(state, entry.Name()))
	}
	for _, entry := range entries {
		if entry.Name() == "owner" {
			continue
		}
		if err := root.Remove(filepath.Join(state, entry.Name())); err != nil {
			return err
		}
	}
	if err := root.Remove(filepath.Join(state, "owner")); err != nil {
		return err
	}
	return root.Remove(state)
}

// CanServePublished checks that existing output belongs to this site and
// matches the preview's base URL and visibility settings.
func CanServePublished(siteRoot, outputDir string, cfg config.SiteConfig) bool {
	return safepath.PublishedOutputMarker(siteRoot, outputDir) == PreviewMarker(siteRoot, cfg)
}

// PreviewMarker identifies the site, base URL and visibility of an unsigned publication.
func PreviewMarker(siteRoot string, cfg config.SiteConfig) string {
	if abs, err := filepath.Abs(siteRoot); err == nil {
		siteRoot = abs
	}
	if real, err := filepath.EvalSymlinks(siteRoot); err == nil {
		siteRoot = real
	}
	settings := fmt.Sprintf("%q %q %t %t", siteRoot, cfg.BaseURL, cfg.Drafts, cfg.Future)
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
		part = strings.ToLower(part)
		if strings.HasPrefix(part, safepath.PublicationStatePrefix) || strings.HasPrefix(part, safepath.PublicationTargetPrefix) ||
			strings.HasPrefix(part, safepath.PublicationPreviewPrefix) || part == safepath.PublicationLockPath {
			return true
		}
	}
	return false
}

func protectRootLayoutOutput(root, target string, cfg config.SiteConfig) error {
	rootLayout := false
	for _, dir := range []string{cfg.ContentDir, cfg.TemplateDir, cfg.DataDir, cfg.ThemesDir} {
		if safepath.CleanRelative(dir) == "." {
			rootLayout = true
			break
		}
	}
	if !rootLayout {
		return nil
	}
	state := safepath.PublicationStatePath(target)
	owned := safepath.IsPublicationState(root, state)
	for _, tree := range []string{target, filepath.Join(state, "previous")} {
		if (tree == target && safepath.IsPublishedOutput(root, tree)) || (tree != target && owned && safepath.HasPublicationTreeMarker(root, tree)) {
			continue
		}
		empty, err := emptyOutput(root, tree)
		if err != nil {
			return err
		}
		if !empty {
			return fmt.Errorf("refuse to replace unowned nonempty output %q with root-level source directories", tree)
		}
	}
	return nil
}

func emptyOutput(root, tree string) (bool, error) {
	dir, err := safepath.OpenDirectory(root, tree)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	file, err := dir.Open(".")
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	_, err = file.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return false, err
}

type overlapChecks struct {
	activeLocks bool
	descendants bool
}

// rejectOverlappingPublications inspects the target, its ancestors, and its
// recovery tree. A publisher checks again with its target lock held, so other
// publishers can see its reservation even before the first stage exists.
func rejectOverlappingPublications(root, target string, checks overlapChecks) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	target = filepath.Join(root, rel)
	check := func(scope, other string) error {
		state := safepath.PublicationStatePath(other)
		if checks.activeLocks {
			for _, lock := range []string{safepath.PublicationTargetLock(other), filepath.Join(state, "lock")} {
				active, err := activePublicationLock(scope, lock)
				if err != nil {
					return err
				}
				if active {
					return fmt.Errorf("output directory %q overlaps active publication %q: %w", target, other, ErrPublicationBusy)
				}
			}
		}
		// A publisher can remove its lock and journal as it finishes. Read
		// the marker after probing the locks so completed output is still seen.
		if safepath.IsPublishedOutput(scope, other) {
			return fmt.Errorf("output directory %q overlaps publication %q", target, other)
		}
		if !safepath.IsPublicationState(scope, state) {
			return nil
		}
		for _, tree := range []string{"previous", "next"} {
			info, err := os.Lstat(filepath.Join(state, tree))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if info.IsDir() {
				return fmt.Errorf("output directory %q overlaps interrupted publication %q", target, other)
			}
		}
		return nil
	}
	var ancestors []string
	for ancestor := filepath.Dir(target); ancestor != filepath.Dir(ancestor); ancestor = filepath.Dir(ancestor) {
		parent := filepath.Dir(ancestor)
		if strings.HasPrefix(filepath.Base(ancestor), safepath.PublicationStatePrefix) && safepath.IsPublicationState(parent, ancestor) {
			return fmt.Errorf("site root %q is inside publication state %q", root, ancestor)
		}
		ancestors = append(ancestors, ancestor)
	}
	for _, ancestor := range ancestors {
		if err := check(filepath.Dir(ancestor), ancestor); err != nil {
			return err
		}
	}
	if !checks.descendants {
		return nil
	}

	trees := []string{target}
	if state := safepath.PublicationStatePath(target); safepath.IsPublicationState(root, state) {
		trees = append(trees, filepath.Join(state, "previous"))
	}
	for _, tree := range trees {
		err := inspectPublicationTree(root, target, tree, func(other string) error { return check(root, other) })
		if err != nil {
			return err
		}
	}
	return nil
}

// Inspect locks, generated trees, recovery journals, and nested site sources.
func inspectPublicationTree(root, target, tree string, checkPublication func(string) error) error {
	return filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if path == tree && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.IsDir() {
			if name, ok := strings.CutPrefix(d.Name(), safepath.PublicationTargetPrefix); ok && d.Type().IsRegular() && filepath.IsLocal(name) && name != "." {
				return checkPublication(filepath.Join(filepath.Dir(path), name))
			}
			if d.Name() == config.DefaultConfigName && d.Type().IsRegular() && nestedSiteSource(root, path) {
				return fmt.Errorf("output directory %q contains nested site source %q", target, filepath.Dir(path))
			}
			return nil
		}
		if path == tree {
			return nil
		}
		if safepath.IsPublishedOutput(root, path) {
			return fmt.Errorf("output directory %q overlaps publication %q", target, path)
		}
		name, journal := strings.CutPrefix(d.Name(), safepath.PublicationStatePrefix)
		if !journal || !filepath.IsLocal(name) || name == "." {
			return nil
		}
		if err := checkPublication(filepath.Join(filepath.Dir(path), name)); err != nil {
			return err
		}
		if safepath.IsPublicationState(root, path) {
			return fs.SkipDir
		}
		return nil
	})
}

func nestedSiteSource(root, configPath string) bool {
	data, err := safepath.ReadFile(root, configPath)
	if err != nil {
		return false
	}
	// An invalid setting elsewhere in the nested config does not turn its
	// source files into generated output.
	var cfg struct {
		BaseURL     string `toml:"base_url"`
		Title       string `toml:"title"`
		ContentDir  string `toml:"content_dir"`
		TemplateDir string `toml:"template_dir"`
		ThemesDir   string `toml:"themes_dir"`
		Theme       string `toml:"theme"`
	}
	defaults := config.DefaultSiteConfig()
	cfg.ContentDir, cfg.TemplateDir, cfg.ThemesDir = defaults.ContentDir, defaults.TemplateDir, defaults.ThemesDir
	if err := toml.Unmarshal(data, &cfg); err != nil || strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Title) == "" {
		return false
	}
	site := filepath.Dir(configPath)
	if content, err := safepath.Join(site, safepath.CleanRelative(cfg.ContentDir)); err == nil && content != site {
		if info, err := os.Lstat(content); err == nil && info.IsDir() {
			return true
		}
	}
	if templates, err := safepath.Join(site, safepath.CleanRelative(cfg.TemplateDir)); err == nil {
		if info, err := os.Lstat(filepath.Join(templates, "base.html")); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	theme := strings.TrimSpace(cfg.Theme)
	if safepath.ValidateRelative("theme", theme, false) != nil {
		return false
	}
	themes, err := safepath.Join(site, safepath.CleanRelative(cfg.ThemesDir))
	if err != nil {
		return false
	}
	info, err := os.Lstat(filepath.Join(themes, theme))
	return err == nil && info.IsDir()
}

func activePublicationLock(root, path string) (bool, error) {
	pathDir := filepath.Dir(path)
	info, err := os.Lstat(pathDir)
	if os.IsNotExist(err) || os.IsPermission(err) || (err == nil && !info.IsDir()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info, err = os.Lstat(path)
	if os.IsNotExist(err) || os.IsPermission(err) || (err == nil && !info.Mode().IsRegular()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer handle.Close()
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false, err
	}
	lock, err := tryPublicationLock(handle, rel, false, true)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || lock == nil {
		return lock == nil, err
	}
	return false, lock.close(false)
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
	canonicalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", err
	}
	canonicalTarget := filepath.Join(canonicalParent, filepath.Base(target))
	paths := []struct{ original, canonical string }{
		{state, filepath.Join(canonicalParent, filepath.Base(state))},
		{safepath.PublicationTargetLock(target), safepath.PublicationTargetLock(canonicalTarget)},
		{safepath.PublicationPreviewLock(target), safepath.PublicationPreviewLock(canonicalTarget)},
		{filepath.Join(absRoot, safepath.PublicationLockPath), filepath.Join(canonicalRoot, safepath.PublicationLockPath)},
	}
	inside := func(candidate, path string) bool {
		rel, err := filepath.Rel(strings.ToLower(path), strings.ToLower(candidate))
		return candidate != "" && err == nil && !safepath.Escapes(rel)
	}
	insideState := func(candidate, canonical string) bool {
		for _, path := range paths {
			if inside(candidate, path.original) || inside(canonical, path.canonical) {
				return true
			}
		}
		return false
	}
	for _, source := range []struct{ field, path string }{
		{"content_dir", cfg.ContentDir}, {"template_dir", cfg.TemplateDir},
		{"static_dir", cfg.StaticDir}, {"themes_dir", cfg.ThemesDir}, {"data_dir", cfg.DataDir},
	} {
		candidate, err := safepath.Join(absRoot, source.path)
		if err != nil {
			return "", err
		}
		canonical, _ := filepath.EvalSymlinks(candidate)
		if insideState(candidate, canonical) {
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

		if insideState(configPath, canonicalConfig) {
			return "", fmt.Errorf("selected config %q overlaps publication state %q", configPath, state)
		}
	}
	return target, nil
}

type recoveryAction int

const (
	noRecovery recoveryAction = iota
	restorePrevious
	restoreOverEmpty
	discardPrevious
)

func planRecovery(root *os.Root, out, previous string) (recoveryAction, error) {
	hasBackup, err := directoryExists(root, previous)
	if err != nil || !hasBackup {
		return noRecovery, err
	}
	hasOutput, err := directoryExists(root, out)
	if err != nil {
		return noRecovery, err
	}
	if !hasOutput {
		return restorePrevious, nil
	}
	target := filepath.Join(root.Name(), out)
	next := filepath.Join(filepath.Dir(previous), "next")
	if _, err := root.Lstat(next); os.IsNotExist(err) && safepath.HasPublicationTreeMarker(root.Name(), target) {
		// Promotion consumes next. The marked replacement reached its final path.
		return discardPrevious, nil
	} else if err != nil && !os.IsNotExist(err) {
		return noRecovery, err
	}
	empty, err := emptyOutput(root.Name(), target)
	if err != nil {
		return noRecovery, err
	}
	if empty {
		return restoreOverEmpty, nil
	}
	return noRecovery, fmt.Errorf("cannot determine which output is current; preserved %q and recovery backup %q", target, filepath.Join(root.Name(), previous))
}

func recoverPublication(root *os.Root, out, previous string) error {
	action, err := planRecovery(root, out, previous)
	if err != nil || action == noRecovery {
		return err
	}
	if action == discardPrevious {
		return root.RemoveAll(previous)
	}
	if action == restoreOverEmpty {
		// Remove only the empty placeholder; any newly added file stops recovery.
		if err := root.Remove(out); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove empty output before recovery: %w", err)
		}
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
