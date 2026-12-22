package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const DefaultConfigName = "config.toml"

func Load(opts Options) (SiteConfig, string, error) {
	siteRoot := opts.SiteRoot
	if siteRoot == "" {
		siteRoot = "."
	}

	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return SiteConfig{}, "", fmt.Errorf("resolve site root %q: %w", siteRoot, err)
	}

	configPath := opts.Path
	if configPath == "" {
		configPath = filepath.Join(absSiteRoot, DefaultConfigName)
	} else if !filepath.IsAbs(configPath) {
		configPath = filepath.Join(absSiteRoot, configPath)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SiteConfig{}, "", fmt.Errorf("load config %q: file does not exist", configPath)
		}
		return SiteConfig{}, "", fmt.Errorf("load config %q: %w", configPath, err)
	}

	var explicit SiteConfig
	strictErr := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&explicit)
	cfg := DefaultSiteConfig()
	// Seed a built-in preset under the key the TOML decoder will use, so
	// padded names inherit omitted fields just like canonical names do.
	for raw := range explicit.Pipeline.Images.Presets {
		name := strings.TrimSpace(raw)
		if preset, ok := cfg.Pipeline.Images.Presets[name]; ok && raw != name {
			cfg.Pipeline.Images.Presets[raw] = preset
			delete(cfg.Pipeline.Images.Presets, name)
		}
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return SiteConfig{}, "", fmt.Errorf("parse config %q: %w", configPath, err)
	}
	cfg.Warnings = append(cfg.Warnings, unknownKeyWarnings(strictErr)...)

	if err := normalize(&cfg); err != nil {
		return SiteConfig{}, "", fmt.Errorf("validate config %q: %w", configPath, err)
	}
	if err := Validate(cfg); err != nil {
		return SiteConfig{}, "", fmt.Errorf("validate config %q: %w", configPath, err)
	}

	if err := ValidateOutputConfig(absSiteRoot, cfg, configPath); err != nil {
		return SiteConfig{}, "", fmt.Errorf("validate config %q: %w", configPath, err)
	}

	return cfg, configPath, nil
}

// unknownKeyWarnings turns unrecognized config keys into warnings rather than
// errors, so a typo is visible but never blocks a build.
func unknownKeyWarnings(err error) []string {
	var strict *toml.StrictMissingError
	if !errors.As(err, &strict) {
		return nil
	}
	warnings := make([]string, 0, len(strict.Errors))
	for _, decodeErr := range strict.Errors {
		key := strings.Join(decodeErr.Key(), ".")
		warnings = append(warnings, fmt.Sprintf("unknown config key %q is ignored", key))
	}
	return warnings
}
