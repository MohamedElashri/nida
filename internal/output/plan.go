package output

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/parallel"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/safepath"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type planEntry struct {
	path   string
	source string
}

// Plan records ownership of every output file. With a staging directory it
// also writes files there. A nil staging directory only records destinations.
type Plan struct {
	stage *os.Root
	files map[string]planEntry
	dirs  map[string]planEntry
}

func NewPlan(stage *os.Root) *Plan {
	return &Plan{stage: stage, files: map[string]planEntry{}, dirs: map[string]planEntry{}}
}

func CheckPlan(siteRoot string, cfg config.SiteConfig, configPath string) (*Plan, error) {
	if _, err := publicationDestination(siteRoot, cfg, configPath); err != nil {
		return nil, err
	}
	plan := NewPlan(nil)
	return plan, plan.addPublicationMarker(cfg)
}

func (p *Plan) addPublicationMarker(cfg config.SiteConfig) error {
	return p.Emit(safepath.PublicationOutputMarker, "publication marker", strings.NewReader(previewMarker(cfg)))
}

// Pages validates ownership in render order before staging independent HTML files.
func (p *Plan) Pages(ctx context.Context, pages []render.Page) error {
	type plannedPage struct {
		path string
		html string
	}
	var files []plannedPage
	if p.stage != nil {
		files = make([]plannedPage, 0, len(pages))
	}
	for _, page := range pages {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		path, err := pagePath(".", page.URL)
		if err != nil {
			return err
		}
		path, err = p.claim(path, fmt.Sprintf("page %q", page.URL))
		if err != nil {
			return err
		}
		if p.stage != nil {
			files = append(files, plannedPage{path, page.Content})
		}
	}
	_, err := parallel.Map(files, func(page plannedPage) (struct{}, error) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, p.write(page.path, strings.NewReader(page.html))
	})
	return err
}

// HasFile reports whether this output path is registered as a file.
func (p *Plan) HasFile(relativePath string) bool {
	path := filepath.FromSlash(relativePath)
	entry, ok := p.files[outputPathKey(path)]
	return ok && entry.path == path
}

func (p *Plan) Emit(relativePath, source string, body io.Reader) error {
	path, err := p.claim(relativePath, source)
	if err != nil || p.stage == nil {
		return err
	}
	return p.write(path, body)
}

func (p *Plan) claim(relativePath, source string) (string, error) {
	if err := safepath.ValidateRelative("output path", relativePath, false); err != nil {
		return "", err
	}
	path := filepath.Clean(filepath.FromSlash(relativePath))
	key := outputPathKey(path)
	if owner, ok := p.files[key]; ok {
		return "", fmt.Errorf("output %q from %s would overwrite %s", path, source, owner.source)
	}
	if owner, ok := p.dirs[key]; ok {
		return "", fmt.Errorf("output %q from %s conflicts with a directory required by %s", path, source, owner.source)
	}
	parent := filepath.Dir(path)
	for dir := parent; dir != "."; dir = filepath.Dir(dir) {
		dirKey := outputPathKey(dir)
		if owner, ok := p.files[dirKey]; ok {
			return "", fmt.Errorf("output %q from %s requires %q to be a directory, but %s writes it as a file", path, source, dir, owner.source)
		}
		if owner, ok := p.dirs[dirKey]; ok {
			if owner.path != dir {
				return "", fmt.Errorf("output %q from %s requires directory %q, which conflicts with %q required by %s", path, source, dir, owner.path, owner.source)
			}
			continue
		}
		p.dirs[dirKey] = planEntry{path: dir, source: source}
	}
	p.files[key] = planEntry{path: path, source: source}
	return path, nil
}

func (p *Plan) write(path string, body io.Reader) error {
	parent := filepath.Dir(path)
	if err := p.stage.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	file, err := p.stage.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, body)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// Use portable output names even when the current build runs on a
// case-sensitive filesystem.
func outputPathKey(name string) string {
	return norm.NFC.String(cases.Fold().String(name))
}
