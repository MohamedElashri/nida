package output

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/parallel"
	"github.com/MohamedElashri/nida/internal/release"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/safepath"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type planEntry struct {
	path   string
	source string
}

type plannedPage struct {
	path string
	html string
}

// Plan records ownership of every output file. With a staging directory it
// also writes files there. A nil staging directory only records destinations.
type Plan struct {
	stage   *os.Root
	files   map[string]planEntry
	dirs    map[string]planEntry
	pages   []plannedPage
	created map[string]bool
}

func NewPlan(stage *os.Root) *Plan {
	p := &Plan{stage: stage, files: map[string]planEntry{}, dirs: map[string]planEntry{}}
	if stage != nil {
		p.created = map[string]bool{".": true}
	}
	return p
}

func CheckPlan(siteRoot string, cfg config.SiteConfig, configPath string) (*Plan, error) {
	root, err := filepath.Abs(siteRoot)
	if err != nil {
		return nil, err
	}
	target, err := publicationDestination(root, cfg, configPath)
	if err != nil {
		return nil, err
	}
	if err := rejectOverlappingPublications(root, target, overlapChecks{descendants: true}); err != nil {
		return nil, err
	}
	if err := protectRootLayoutOutput(root, target, cfg); err != nil {
		return nil, err
	}
	state := safepath.PublicationStatePath(target)
	if safepath.IsPublicationState(root, state) {
		dir, err := os.OpenRoot(root)
		if err != nil {
			return nil, err
		}
		defer func() { _ = dir.Close() }()
		out, err := filepath.Rel(root, target)
		if err != nil {
			return nil, err
		}
		if _, err := planRecovery(dir, out, filepath.Join(safepath.PublicationStatePath(out), "previous")); err != nil {
			return nil, err
		}
	}
	plan := NewPlan(nil)
	return plan, plan.addPublicationMarker(PreviewMarker(root, cfg))
}

func (p *Plan) addPublicationMarker(marker string) error {
	if err := p.Emit(safepath.PublicationOutputMarker, "publication marker", strings.NewReader(marker)); err != nil || p.stage == nil {
		return err
	}
	return p.writePublicationMarker(marker)
}

func (p *Plan) writePublicationMarker(marker string) error {
	bound, err := safepath.BindPublicationMarker(p.stage, marker)
	if err != nil {
		return err
	}
	return p.stage.WriteFile(safepath.PublicationOutputMarker, []byte(bound), 0o644)
}

// AddPages claims paths in render order so later producers cannot overwrite them.
func (p *Plan) AddPages(ctx context.Context, pages []render.Page) error {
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
		path, err := PagePath(page.URL)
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
	p.pages = files
	return nil
}

// WritePages transforms and stages the claimed pages in parallel.
func (p *Plan) WritePages(ctx context.Context, rewrite func(path, source string) string) error {
	for _, page := range p.pages {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if err := p.makeDirectory(filepath.Dir(page.path)); err != nil {
			return err
		}
	}
	_, err := parallel.Map(p.pages, func(page plannedPage) (struct{}, error) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return struct{}{}, err
			}
		}
		if rewrite != nil {
			page.html = rewrite(filepath.ToSlash(page.path), page.html)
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
	if err := p.makeDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	return p.write(path, body)
}

// SignRelease adds proof for the final bytes after all output producers finish.
func (p *Plan) SignRelease(ctx context.Context, signer *release.Signer) (string, error) {
	page, err := signer.InformationPage()
	if err != nil {
		return "", err
	}
	if err := p.Emit(release.InformationPath, "release information page", bytes.NewReader(page)); err != nil {
		return "", err
	}
	body, signature, id, err := signer.Sign(ctx, p.stage)
	if err != nil {
		return "", err
	}
	if err := p.Emit(release.ManifestPath, "signed release manifest", bytes.NewReader(body)); err != nil {
		return "", err
	}
	if err := p.Emit(release.SignaturePath, "release signature", bytes.NewReader(signature)); err != nil {
		return "", err
	}
	// A signed tree belongs to Nida, but serve must refresh it before serving
	// previews because live reload can change HTML after signing.
	if err := p.writePublicationMarker(safepath.PublicationMarker); err != nil {
		return "", err
	}
	return id, nil
}

// CheckPageClaim checks a page route against the current output plan without
// adding the page or changing ownership of its parent directories.
func (p *Plan) CheckPageClaim(url string) error {
	path, err := PagePath(url)
	if err != nil {
		return err
	}
	_, _, _, err = p.checkClaim(path, fmt.Sprintf("page %q", url))
	return err
}

func (p *Plan) claim(relativePath, source string) (string, error) {
	path, key, existingParent, err := p.checkClaim(relativePath, source)
	if err != nil {
		return "", err
	}
	// Claim directories only after validating their entire path.
	for dir := filepath.Dir(path); dir != existingParent; dir = filepath.Dir(dir) {
		p.dirs[outputPathKey(dir)] = planEntry{path: dir, source: source}
	}
	p.files[key] = planEntry{path: path, source: source}
	return path, nil
}

func (p *Plan) checkClaim(relativePath, source string) (path, key, existingParent string, err error) {
	if err := safepath.ValidateRelative("output path", relativePath, false); err != nil {
		return "", "", "", err
	}
	path = filepath.Clean(filepath.FromSlash(relativePath))
	key = outputPathKey(path)
	if owner, ok := p.files[key]; ok {
		return "", "", "", fmt.Errorf("output %q from %s would overwrite %s", filepath.ToSlash(path), source, owner.source)
	}
	if owner, ok := p.dirs[key]; ok {
		return "", "", "", fmt.Errorf("output %q from %s conflicts with a directory required by %s", filepath.ToSlash(path), source, owner.source)
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		dirKey := outputPathKey(dir)
		if owner, ok := p.files[dirKey]; ok {
			return "", "", "", fmt.Errorf("output %q from %s requires %q to be a directory, but %s writes it as a file", filepath.ToSlash(path), source, filepath.ToSlash(dir), owner.source)
		}
		if owner, ok := p.dirs[dirKey]; ok {
			if owner.path != dir {
				return "", "", "", fmt.Errorf("output %q from %s requires directory %q, which conflicts with %q required by %s", filepath.ToSlash(path), source, filepath.ToSlash(dir), filepath.ToSlash(owner.path), owner.source)
			}
			return path, key, dir, nil // This directory and its ancestors were already claimed.
		}
	}
	return path, key, ".", nil
}

// makeDirectory records directories built by this plan so parallel page
// writes can open their destinations directly.
func (p *Plan) makeDirectory(dir string) error {
	if p.created[dir] {
		return nil
	}
	if err := p.makeDirectory(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := p.stage.Mkdir(dir, 0o755); err != nil {
		if !os.IsExist(err) {
			return err
		}
		info, statErr := p.stage.Lstat(dir)
		if statErr != nil || !info.IsDir() {
			return err
		}
	}
	p.created[dir] = true
	return nil
}

func (p *Plan) write(path string, body io.Reader) error {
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
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			return norm.NFC.String(cases.Fold().String(name))
		}
	}
	return strings.ToLower(name)
}
