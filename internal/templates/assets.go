package templates

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
	_ "golang.org/x/image/webp"
)

func assetURLFunc(cfg config.SiteConfig) func(string) (string, error) {
	return func(value string) (string, error) {
		assetPath, suffix, err := splitAssetPath(value)
		if err != nil {
			return "", err
		}
		return joinBasePath(config.BasePath(cfg.BaseURL), assetPath) + suffix, nil
	}
}

func imageVariantFunc(cfg config.SiteConfig) func(string, int) (string, error) {
	assetURL := assetURLFunc(cfg)
	return func(value string, width int) (string, error) {
		if width <= 0 {
			return "", fmt.Errorf("image variant width must be greater than 0")
		}
		variant, err := imageVariantPath(value, width)
		if err != nil {
			return "", err
		}
		return assetURL(variant)
	}
}

func imageSrcsetFunc(cfg config.SiteConfig, imageInfo func(string) pipeline.ImageMetadata) func(string) (string, error) {
	return func(value string) (string, error) {
		return imageSrcset(value, cfg.Pipeline.Images.Widths, cfg, imageInfo)
	}
}

func imagePresetSrcsetFunc(cfg config.SiteConfig, imageInfo func(string) pipeline.ImageMetadata) func(string, string) (string, error) {
	return func(name, value string) (string, error) {
		preset, ok := cfg.Pipeline.Images.Presets[strings.TrimSpace(name)]
		if !ok {
			return "", fmt.Errorf("unknown image preset %q", name)
		}
		return imageSrcset(value, preset.Widths, cfg, imageInfo)
	}
}

func imagePresetSizesFunc(cfg config.SiteConfig) func(string) (string, error) {
	return func(name string) (string, error) {
		preset, ok := cfg.Pipeline.Images.Presets[strings.TrimSpace(name)]
		if !ok {
			return "", fmt.Errorf("unknown image preset %q", name)
		}
		return preset.Sizes, nil
	}
}

// imageSrcset lists only the original and the variants the pipeline can
// publish for a known static image.
func imageSrcset(value string, widths []int, cfg config.SiteConfig, imageInfo func(string) pipeline.ImageMetadata) (string, error) {
	assetPath, suffix, err := splitAssetPath(value)
	if err != nil {
		return "", err
	}
	if decoded, err := url.PathUnescape(assetPath); err == nil {
		assetPath = decoded
	}
	info := imageInfo(assetPath)
	if info.Width <= 0 {
		return "", nil
	}

	basePath := config.BasePath(cfg.BaseURL)
	escapedPath := route.EscapePath(assetPath)
	original := joinBasePath(basePath, escapedPath) + strings.ReplaceAll(suffix, " ", "%20") + " " + strconv.Itoa(info.Width) + "w"
	if !cfg.Pipeline.Images.Enabled || !info.Resizable {
		return original, nil
	}
	uniqueWidths := uniquePositiveWidths(widths)
	candidates := make([]string, 0, len(uniqueWidths)+1)
	for _, width := range uniqueWidths {
		if width < info.Width {
			variant, err := imageVariantPath(escapedPath, width)
			if err != nil {
				return "", err
			}
			candidates = append(candidates, joinBasePath(basePath, variant)+" "+strconv.Itoa(width)+"w")
		}
	}
	candidates = append(candidates, original)
	return strings.Join(candidates, ", "), nil
}

// staticImageMetadata looks up an image in static and theme directories.
// It caches the zero value for missing or unrecognized images.
func staticImageMetadata(siteRoot string, cfg config.SiteConfig) func(string) pipeline.ImageMetadata {
	roots, _ := themes.StaticDirs(siteRoot, cfg)
	var mu sync.Mutex
	images := map[string]pipeline.ImageMetadata{}
	return func(assetPath string) pipeline.ImageMetadata {
		mu.Lock()
		defer mu.Unlock()
		if info, ok := images[assetPath]; ok {
			return info
		}
		var info pipeline.ImageMetadata
		for _, root := range roots {
			file, err := safepath.Join(root, assetPath)
			if err != nil {
				continue
			}
			if f, err := safepath.OpenFile(siteRoot, file); err == nil {
				info = pipeline.ReadImageMetadata(f)
				_ = f.Close()
				break
			}
		}
		images[assetPath] = info
		return info
	}
}

func imageVariantPath(value string, width int) (string, error) {
	assetPath, suffix, err := splitAssetPath(value)
	if err != nil {
		return "", err
	}
	if suffix != "" {
		return "", fmt.Errorf("image variant paths must not include query strings or fragments")
	}
	ext := path.Ext(assetPath)
	if ext == "" {
		return "", fmt.Errorf("image path %q has no extension", value)
	}
	base := strings.TrimSuffix(assetPath, ext)
	return base + "." + strconv.Itoa(width) + "w" + ext, nil
}

func splitAssetPath(value string) (string, string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", "", fmt.Errorf("asset path must not be empty")
	}
	if strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, "//") {
		return "", "", fmt.Errorf("asset path must be site-relative, got %q", value)
	}

	cleanValue, suffix := route.SplitSuffix(trimmed)
	cleanValue = strings.TrimPrefix(cleanValue, "/")
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(cleanValue)))
	if cleaned == "." || cleaned == "" {
		return "", "", fmt.Errorf("asset path must not be empty")
	}
	if safepath.Escapes(cleaned) {
		return "", "", fmt.Errorf("asset path must stay inside the static directory")
	}
	return cleaned, suffix, nil
}

func joinBasePath(basePath, assetPath string) string {
	assetPath = strings.Trim(assetPath, "/")
	if basePath == "" {
		return "/" + assetPath
	}
	return strings.TrimSuffix(basePath, "/") + "/" + assetPath
}

func uniquePositiveWidths(widths []int) []int {
	seen := map[int]bool{}
	result := make([]int, 0, len(widths))
	for _, width := range widths {
		if width <= 0 || seen[width] {
			continue
		}
		seen[width] = true
		result = append(result, width)
	}
	slices.Sort(result)
	return result
}
