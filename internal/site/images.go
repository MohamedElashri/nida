package site

import (
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	_ "golang.org/x/image/webp"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/markdown"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/safepath"
	"github.com/MohamedElashri/nida/internal/themes"
)

// imageResolver gives Markdown images their intrinsic size and, when the
// image pipeline is enabled, a srcset of the generated width variants.
type imageResolver struct {
	cfg         config.SiteConfig
	basePath    string
	siteRoot    string
	contentRoot string
	staticRoots []string

	mu    sync.Mutex
	files map[string]pipeline.ImageMetadata
}

func newImageResolver(siteRoot string, cfg config.SiteConfig) *imageResolver {
	absSiteRoot, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil
	}
	basePath, _ := url.PathUnescape(config.BasePath(cfg.BaseURL))
	r := &imageResolver{
		cfg:      cfg,
		basePath: basePath,
		siteRoot: absSiteRoot,
		files:    map[string]pipeline.ImageMetadata{},
	}
	if root, err := safepath.Join(absSiteRoot, cfg.ContentDir); err == nil {
		r.contentRoot = root
	}
	r.staticRoots, _ = themes.StaticDirs(absSiteRoot, cfg)
	return r
}

func (r *imageResolver) Image(src string, page *content.Page) (markdown.ImageInfo, bool) {
	parsed, err := url.Parse(src)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Path == "" {
		return markdown.ImageInfo{}, false
	}
	urlPath := parsed.Path

	var rel string
	var roots []string
	switch {
	case strings.HasPrefix(urlPath, "/"):
		var underBase bool
		rel, underBase = strings.CutPrefix(urlPath, r.basePath+"/")
		if !underBase {
			rel = strings.TrimPrefix(urlPath, "/")
		}
		roots = r.staticRoots
	case page != nil && page.IsBundle && r.contentRoot != "":
		rel = path.Join(page.BundleDir, urlPath)
		roots = []string{r.contentRoot}
	}

	for _, root := range roots {
		file, err := safepath.Join(root, rel)
		if err != nil {
			continue
		}
		meta, found := r.metadata(file)
		if !found {
			continue
		}
		if meta.Width <= 0 {
			break
		}
		info := markdown.ImageInfo{Width: meta.Width, Height: meta.Height}
		if r.cfg.Pipeline.Images.Enabled && meta.Resizable {
			// Static and bundle derivatives both use name.<width>w.ext.
			info.Srcset, info.Sizes = r.srcset(parsed, meta.Width)
		}
		return info, true
	}
	return markdown.ImageInfo{}, false
}

// srcset lists variants narrower than the original, then the original, using
// the content preset widths (or pipeline.images.widths without one).
func (r *imageResolver) srcset(original *url.URL, width int) (string, string) {
	widths := r.cfg.Pipeline.Images.Widths
	sizes := ""
	if preset, ok := r.cfg.Pipeline.Images.Presets["content"]; ok {
		widths, sizes = preset.Widths, preset.Sizes
	}
	widths = slices.Clone(widths)
	slices.Sort(widths)
	widths = slices.Compact(widths)

	ext := path.Ext(original.Path)
	base := strings.TrimSuffix(original.Path, ext)
	var candidates []string
	for _, w := range widths {
		if w > 0 && w < width {
			descriptor := strconv.Itoa(w) + "w"
			variant := &url.URL{Path: base + "." + descriptor + ext}
			candidates = append(candidates, variant.String()+" "+descriptor)
		}
	}
	if len(candidates) == 0 {
		return "", ""
	}
	// url.URL escapes the path and fragment, but keeps RawQuery as written.
	// Literal spaces in a query would split the URL from its descriptor.
	candidates = append(candidates, strings.ReplaceAll(original.String(), " ", "%20")+" "+strconv.Itoa(width)+"w")
	return strings.Join(candidates, ", "), sizes
}

// metadata reports whether the source could be opened. An undecodable
// image still shadows images with the same path in lower-priority roots.
func (r *imageResolver) metadata(file string) (pipeline.ImageMetadata, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if meta, ok := r.files[file]; ok {
		return meta, true
	}
	f, err := safepath.OpenFile(r.siteRoot, file)
	if err != nil {
		return pipeline.ImageMetadata{}, false
	}
	meta := pipeline.ReadImageMetadata(f)
	_ = f.Close()
	r.files[file] = meta
	return meta, true
}
