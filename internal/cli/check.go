package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"time"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/linkcheck"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/pipeline"
)

// runCheck runs the build up to the write plan, with diagnostics on, and
// writes nothing. --external also requests outbound links.
func runCheck(stdout, stderr io.Writer, opts commandOptions) int {
	started := time.Now()
	cfg, path, err := loadCommandConfig(opts)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	writeWarnings(stderr, cfg.Warnings)
	cfg.Diagnostics.Enabled = true

	result, err := checkSite(opts.siteRoot, cfg, path, !opts.compileSass)
	if errors.Is(err, pipeline.ErrSassDeferred) {
		err = errSassOptIn
	}
	if err != nil {
		return writeCommandError(stderr, err)
	}
	state, pages := result.state, result.pages

	colors := colorsFor(stdout)
	external := ""
	if opts.external {
		base, err := url.Parse(cfg.BaseURL)
		if err != nil {
			return writeCommandError(stderr, err)
		}
		sources := make([]linkcheck.Source, 0, len(state.Index.AllPages)+len(state.Index.SectionLookup))
		for _, page := range state.Index.AllPages {
			sources = append(sources, linkcheck.Source{Path: page.RelativePath, HTML: page.BodyHTML})
		}
		for _, sectionPath := range slices.Sorted(maps.Keys(state.Index.SectionLookup)) {
			section := state.Index.SectionLookup[sectionPath]
			if section.BodyHTML != "" {
				sources = append(sources, linkcheck.Source{Path: section.RelativePath, HTML: section.BodyHTML})
			}
		}
		links := linkcheck.Collect(sources, base.Scheme)
		client := linkcheck.NewClient(opts.allowPrivateLinks)
		defer client.CloseIdleConnections()
		problems := linkcheck.Check(context.Background(), links, client)
		for _, problem := range problems {
			_, _ = fmt.Fprintf(stderr, "%s %s: %s (in %v)\n", colorsFor(stderr).error("broken link:"), problem.URL, problem.Message, problem.Pages)
		}
		if len(problems) > 0 {
			return writeCommandError(stderr, fmt.Errorf("%d of %d external links failed", len(problems), len(links)))
		}
		external = fmt.Sprintf(" external_links=%d", len(links))
	}

	_, _ = fmt.Fprintf(stdout, "%s %s config=%s pages=%d routes=%d warnings=%d%s time=%s\n", colors.command("nida check:"), colors.success("ok"), path, len(state.Index.AllPages), len(pages), len(cfg.Warnings), external, formatElapsed(time.Since(started)))
	return 0
}

func checkSite(siteRoot string, cfg config.SiteConfig, configPath string, deferSass bool) (buildResult, error) {
	plan, err := output.CheckPlan(siteRoot, cfg, configPath)
	if err != nil {
		return buildResult{}, outputCheckError{err}
	}
	result, err := renderBuildState(siteRoot, cfg, configPath, plan.Emit, nil)
	if err != nil {
		return buildResult{}, err
	}
	if err := emitSite(siteRoot, result, plan, "", pipeline.EmitOptions{DeferSass: deferSass, PlanOnly: true}); err != nil {
		return buildResult{}, outputCheckError{err}
	}
	return result, nil
}

type outputCheckError struct{ err error }

func (e outputCheckError) Error() string { return e.err.Error() }
func (e outputCheckError) Unwrap() error { return e.err }

func formatElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
