package output

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/safepath"
)

// Plan records ownership of every output file. With a staging directory it
// also writes files there. A nil staging directory only records destinations.
type Plan struct {
	stage *os.Root
	files map[string]string
	dirs  map[string]string
}

func NewPlan(stage *os.Root) *Plan {
	return &Plan{stage: stage, files: map[string]string{}, dirs: map[string]string{}}
}

func CheckPlan(siteRoot string, cfg config.SiteConfig, configPath string) (*Plan, error) {
	if _, err := publicationDestination(siteRoot, cfg, configPath); err != nil {
		return nil, err
	}
	plan := NewPlan(nil)
	return plan, plan.addPublicationMarker()
}

func (p *Plan) addPublicationMarker() error {
	return p.Emit(safepath.PublicationOutputMarker, "publication marker", strings.NewReader(safepath.PublicationMarker))
}

func (p *Plan) Page(page render.Page) error {
	path, err := pagePath(".", page.URL)
	if err != nil {
		return err
	}
	return p.Emit(path, fmt.Sprintf("page %q", page.URL), strings.NewReader(page.Content))
}

// HasFile reports whether this output path is registered as a file.
func (p *Plan) HasFile(relativePath string) bool {
	_, ok := p.files[filepath.FromSlash(relativePath)]
	return ok
}

func (p *Plan) Emit(relativePath, source string, body io.Reader) error {
	if err := safepath.ValidateRelative("output path", relativePath, false); err != nil {
		return err
	}
	path := filepath.Clean(filepath.FromSlash(relativePath))
	if owner, ok := p.files[path]; ok {
		return fmt.Errorf("output %q from %s would overwrite %s", path, source, owner)
	}
	if owner, ok := p.dirs[path]; ok {
		return fmt.Errorf("output %q from %s conflicts with a directory required by %s", path, source, owner)
	}
	parent := filepath.Dir(path)
	for dir := parent; dir != "."; dir = filepath.Dir(dir) {
		if owner, ok := p.files[dir]; ok {
			return fmt.Errorf("output %q from %s requires %q to be a directory, but %s writes it as a file", path, source, dir, owner)
		}
		if _, ok := p.dirs[dir]; !ok {
			p.dirs[dir] = source
		}
	}
	p.files[path] = source
	if p.stage == nil {
		return nil
	}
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
