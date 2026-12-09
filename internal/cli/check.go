package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/MohamedElashri/nida/internal/linkcheck"
	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/render"
	"github.com/MohamedElashri/nida/internal/site"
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

	state, err := site.Load(opts.siteRoot, cfg)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	pages, err := render.RenderSite(opts.siteRoot, cfg, state)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	plan, err := output.CheckPlan(opts.siteRoot, cfg, path)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	if err := emitSite(opts.siteRoot, buildResult{cfg: cfg, state: state, pages: pages}, plan, nil); err != nil {
		return writeCommandError(stderr, err)
	}

	colors := colorsFor(stdout)
	external := ""
	if opts.external {
		sources := make([]linkcheck.Source, 0, len(state.Index.AllPages))
		for _, page := range state.Index.AllPages {
			sources = append(sources, linkcheck.Source{Path: page.RelativePath, HTML: page.BodyHTML})
		}
		links := linkcheck.Collect(sources)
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

func formatElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
