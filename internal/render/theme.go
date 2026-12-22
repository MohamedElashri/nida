package render

import (
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

const (
	maxInlineCSSBytes = 16 << 20
	maxCSSIncludes    = 1024
)

var cssInclude = regexp.MustCompile(`\{%\s*include\s+"([^"]+)"(?:\s+ignore missing)?\s*%\}`)

func buildTheme(siteRoot string, cfg config.SiteConfig) (Theme, error) {
	chain, err := themes.Chain(siteRoot, cfg)
	if err != nil {
		return Theme{}, fmt.Errorf("load theme chain: %w", err)
	}

	mergedExtra := themes.MergeExtra(chain, cfg.Extra)

	inlineCSS, err := loadInlineCSS(siteRoot, cfg, chain)
	if err != nil && !os.IsNotExist(err) {
		return Theme{}, fmt.Errorf("load inline css: %w", err)
	}
	return Theme{
		Extra:      mergedExtra,
		InlineCSS:  template.CSS(inlineCSS),
		MainMenu:   navItems(mergedExtra["main_menu"]),
		Social:     navItems(mergedExtra["social_icons"]),
		FooterText: nestedStringOr(mergedExtra, "footer", "text", cfg.Title),
		DateFormat: nestedStringOr(mergedExtra, "", "date_format", "%Y-%m-%d"),
		AuthorName: nestedStringOr(mergedExtra, "author", "name", cfg.Title),
		Favicon: Favicon{
			Webmanifest:    nestedStringOr(mergedExtra, "favicon", "webmanifest", ""),
			Favicon16x16:   nestedStringOr(mergedExtra, "favicon", "favicon_16x16", ""),
			Favicon32x32:   nestedStringOr(mergedExtra, "favicon", "favicon_32x32", ""),
			AppleTouchIcon: nestedStringOr(mergedExtra, "favicon", "apple_touch_icon", ""),
		},
		Umami: Umami{
			Enabled:   nestedBoolOr(mergedExtra, "umami", "enabled", false),
			Src:       nestedStringOr(mergedExtra, "umami", "src", ""),
			WebsiteID: nestedStringOr(mergedExtra, "umami", "website_id", ""),
		},
	}, nil
}

// loadInlineCSS reads style.css.html from the site templates, then each
// theme (child first), falling back to static/site.css.
func loadInlineCSS(siteRoot string, cfg config.SiteConfig, chain []themes.Theme) (string, error) {
	local, err := safepath.Join(siteRoot, filepath.Join(cfg.TemplateDir, "style.css.html"))
	if err != nil {
		return "", err
	}
	candidates := []string{local}
	for _, theme := range slices.Backward(chain) {
		candidates = append(candidates, filepath.Join(theme.Dir, "style.css.html"))
	}
	for _, path := range candidates {
		expanded, err := expandInlineCSS(siteRoot, path)
		if !os.IsNotExist(err) {
			return expanded, err
		}
	}
	fallback, err := safepath.Join(siteRoot, filepath.Join(cfg.StaticDir, "site.css"))
	if err != nil {
		return "", err
	}
	return readInlineCSS(siteRoot, fallback, maxInlineCSSBytes)
}

func readInlineCSS(siteRoot, path string, limit int) (string, error) {
	file, err := safepath.OpenFile(siteRoot, path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return "", fmt.Errorf("read inline css %q: %w", path, err)
	}
	if len(data) > limit {
		return "", fmt.Errorf("inline css exceeds the %d MiB input limit at %q", maxInlineCSSBytes>>20, path)
	}
	return string(data), nil
}

func expandInlineCSS(siteRoot, path string) (string, error) {
	var css strings.Builder
	active := map[string]bool{}
	remainingBytes, remainingIncludes := maxInlineCSSBytes, maxCSSIncludes
	var expand func(string) error
	expand = func(file string) error {
		if active[file] {
			return fmt.Errorf("circular inline css include %q", file)
		}
		text, err := readInlineCSS(siteRoot, file, remainingBytes)
		if err != nil {
			return err
		}
		remainingBytes -= len(text)
		active[file] = true
		defer delete(active, file)

		last := 0
		for _, match := range cssInclude.FindAllStringSubmatchIndex(text, remainingIncludes+1) {
			if remainingIncludes == 0 {
				return fmt.Errorf("inline css exceeds the limit of %d includes at %q", maxCSSIncludes, file)
			}
			remainingIncludes--
			css.WriteString(text[last:match[0]])
			include, err := safepath.Join(filepath.Dir(file), text[match[2]:match[3]])
			if err != nil {
				return err
			}
			if err := expand(include); err != nil && !os.IsNotExist(err) {
				return err
			}
			last = match[1]
		}
		css.WriteString(text[last:])
		return nil
	}
	if err := expand(path); err != nil {
		return "", err
	}
	return css.String(), nil
}

func navItems(value any) []NavItem {
	raw, ok := value.([]any)
	if !ok {
		return nil
	}
	items := make([]NavItem, 0, len(raw))
	for _, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		urlValue, _ := m["url"].(string)
		name = strings.TrimSpace(name)
		urlValue = strings.TrimSpace(urlValue)
		if name == "" || urlValue == "" {
			continue
		}
		items = append(items, NavItem{Name: name, URL: urlValue})
	}
	return items
}

func nestedStringOr(values map[string]any, mapKey, key, fallback string) string {
	if mapKey == "" {
		if value, ok := values[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	raw, ok := values[mapKey].(map[string]any)
	if !ok {
		return fallback
	}
	value, ok := raw[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}

func nestedBoolOr(values map[string]any, mapKey, key string, fallback bool) bool {
	raw, ok := values[mapKey].(map[string]any)
	if !ok {
		return fallback
	}
	value, ok := raw[key].(bool)
	if !ok {
		return fallback
	}
	return value
}
