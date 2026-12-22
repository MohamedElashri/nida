package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/MohamedElashri/nida/internal/linkcheck"
	"github.com/MohamedElashri/nida/internal/release"
)

const experimentalReleaseWarning = "signed site releases are experimental"

func runVerify(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fingerprint := fs.String("key", "", "trusted OpenPGP primary key fingerprint")
	baseURL := fs.String("base-url", "", "expected HTTPS site URL for a local build")
	var releaseID string
	fs.Func("release", "expected SHA-256 release ID", func(value string) error {
		if value == "" {
			return errors.New("expected release ID is required")
		}
		releaseID = value
		return nil
	})
	targets, err := parseArgs(fs, args)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	if len(targets) != 1 || *fingerprint == "" {
		return writeCommandError(stderr, errors.New("verify expects --key and one HTTPS URL or output directory"))
	}
	target := targets[0]
	remote := strings.Contains(target, "://")
	if remote && *baseURL != "" {
		return writeCommandError(stderr, errors.New("pass --base-url only when verifying an output directory"))
	}
	if !remote && *baseURL == "" {
		return writeCommandError(stderr, errors.New("verifying an output directory requires --base-url"))
	}
	writeWarnings(stderr, []string{experimentalReleaseWarning})
	ctx := context.Background()
	var verified release.Verified
	if remote {
		verified, err = release.VerifyURL(ctx, target, releaseID, *fingerprint, linkcheck.NewClient(false))
	} else {
		verified, err = release.VerifyDirectory(ctx, target, *baseURL, releaseID, *fingerprint)
	}
	if err != nil {
		return writeCommandError(stderr, err)
	}
	_, _ = fmt.Fprintf(stdout, "Verified %d files for %s\nRelease %s\n", verified.FileCount, verified.Site, verified.ID)
	if verified.SourceRevision != "" {
		_, _ = fmt.Fprintf(stdout, "Declared source revision %s\n", verified.SourceRevision)
	}
	return 0
}
