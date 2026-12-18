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

func runKeygen(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	paths, err := parseArgs(fs, args)
	if err != nil {
		return writeCommandError(stderr, err)
	}
	if len(paths) != 1 {
		return writeCommandError(stderr, errors.New("keygen expects one private key path"))
	}
	writeWarnings(stderr, []string{experimentalReleaseWarning})
	public, err := release.GenerateKey(paths[0])
	if err != nil {
		return writeCommandError(stderr, fmt.Errorf("write signing key: %w", err))
	}
	if _, err := stdout.Write(public); err != nil {
		return writeCommandError(stderr, fmt.Errorf("write public key: %w", err))
	}
	return 0
}

func runVerify(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	keyPath := fs.String("key", "", "trusted Ed25519 public key")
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
	if len(targets) != 1 || *keyPath == "" {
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
	key, err := release.ReadPublicKey(*keyPath)
	if err != nil {
		return writeCommandError(stderr, fmt.Errorf("load trusted public key: %w", err))
	}

	var verified release.Verified
	if remote {
		verified, err = release.VerifyURL(context.Background(), target, releaseID, key, linkcheck.NewClient(false))
	} else {
		verified, err = release.VerifyDirectory(target, *baseURL, releaseID, key)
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
