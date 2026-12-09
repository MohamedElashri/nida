package output

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
)

// Publish builds in a sibling temporary directory. If generation fails, the
// existing output is still in place. If promotion fails, restore the backup.
func Publish(siteRoot string, cfg config.SiteConfig, generate func(*Plan, string) error) error {
	absRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return err
	}
	target, err := outputDirectory(absRoot, cfg)
	if err != nil {
		return err
	}
	out, err := filepath.Rel(absRoot, target)
	if err != nil {
		return err
	}
	if err := safepath.ValidateRelative("output directory", out, false); err != nil {
		return err
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(target), ".nida-build-")
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absRoot, temp)
	if err != nil {
		_ = os.Remove(temp)
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = root.RemoveAll(rel)
		}
	}()
	next := filepath.Join(rel, "next")
	if err := root.Mkdir(next, 0o755); err != nil {
		return err
	}
	stage, err := root.OpenRoot(next)
	if err != nil {
		return err
	}
	buildErr := generate(NewPlan(stage), next)
	closeErr := stage.Close()
	if err := errors.Join(buildErr, closeErr); err != nil {
		return err
	}

	// Serialize the two renames for competing Nida builds.
	lock := out + ".nida-lock"
	if err := root.Mkdir(lock, 0o700); err != nil {
		return fmt.Errorf("lock output directory %q: %w", target, err)
	}
	defer root.Remove(lock)
	if err := safepath.EnsureNoSymlinkPath(absRoot, target); err != nil {
		return err
	}
	backup := filepath.Join(rel, "previous")
	hadPrevious := false
	if err := root.Rename(out, backup); err == nil {
		hadPrevious = true
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("set aside previous output: %w", err)
	}
	if err := root.Rename(next, out); err != nil {
		if hadPrevious {
			if restoreErr := root.Rename(backup, out); restoreErr != nil {
				keepBackup = true
				return errors.Join(err, fmt.Errorf("restore previous output from %q: %w", filepath.Join(absRoot, backup), restoreErr))
			}
		}
		return fmt.Errorf("publish output: %w", err)
	}
	return nil
}
