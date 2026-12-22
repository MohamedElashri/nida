package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MohamedElashri/nida/internal/safepath"
)

// Verified describes a release checked against the caller's trust anchor.
type Verified struct {
	Site           string
	ID             string
	SourceRevision string
	FileCount      int
}

// VerifyDirectory checks the full local file inventory against a signed release.
func VerifyDirectory(ctx context.Context, dir, siteURL, expectedID, fingerprint string) (Verified, error) {
	site, err := parseSiteURL(siteURL)
	if err != nil {
		return Verified{}, err
	}
	root, err := safepath.OpenDirectory(dir, dir)
	if err != nil {
		return Verified{}, err
	}
	defer root.Close()
	open := func(name string) (io.ReadCloser, error) {
		return safepath.OpenAt(root, filepath.FromSlash(name))
	}
	result, names, err := verify(ctx, site.String(), expectedID, fingerprint, open)
	if err != nil {
		return Verified{}, err
	}
	actual, err := listFiles(root)
	if err != nil {
		return Verified{}, err
	}
	if !slices.Equal(names, actual) {
		return Verified{}, errors.New("directory contains files outside the signed release")
	}
	return result, nil
}

// VerifyURL checks the signed files served by an HTTPS site. HTTP does not
// expose an inventory of other server paths.
func VerifyURL(ctx context.Context, siteURL, expectedID, fingerprint string, client *http.Client) (Verified, error) {
	site, err := parseSiteURL(siteURL)
	if err != nil {
		return Verified{}, err
	}
	requestClient := *client
	requestClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	open := func(name string) (io.ReadCloser, error) {
		target := *site
		if name == "index.html" || strings.HasSuffix(name, "/index.html") {
			name = strings.TrimSuffix(name, "index.html")
		}
		target.Path += name
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := requestClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, target.String())
		}
		return resp.Body, nil
	}
	result, _, err := verify(ctx, site.String(), expectedID, fingerprint, open)
	return result, err
}

func verify(ctx context.Context, site, expectedID, fingerprint string, open func(string) (io.ReadCloser, error)) (Verified, []string, error) {
	if expectedID != "" && !isHex(expectedID, 64) {
		return Verified{}, nil, errors.New("expected release ID must be a lowercase SHA-256 digest")
	}
	key, err := openPGPKey(fingerprint)
	if err != nil {
		return Verified{}, nil, err
	}
	read := func(name string, limit int64) ([]byte, error) {
		in, err := open(name)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
		defer in.Close()
		data, err := readLimited(in, limit)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		return data, nil
	}
	body, err := read(ManifestPath, maxManifestSize)
	if err != nil {
		return Verified{}, nil, err
	}
	signature, err := read(SignaturePath, maxSignatureSize)
	if err != nil {
		return Verified{}, nil, err
	}
	if err := key.verify(ctx, body, signature); err != nil {
		return Verified{}, nil, err
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return Verified{}, nil, fmt.Errorf("parse signed manifest: %w", err)
	}
	if m.Version != manifestVersion {
		return Verified{}, nil, fmt.Errorf("unsupported release manifest version %d", m.Version)
	}
	if m.Site != site {
		return Verified{}, nil, fmt.Errorf("release was signed for %q, expected %q", m.Site, site)
	}
	id := sha256Hex(body)
	if expectedID != "" && expectedID != id {
		return Verified{}, nil, fmt.Errorf("release ID is %s, expected %s", id, expectedID)
	}
	if m.SourceRevision != "" && !isHex(m.SourceRevision, 40) && !isHex(m.SourceRevision, 64) {
		return Verified{}, nil, errors.New("invalid source revision in signed manifest")
	}
	names := make([]string, 0, len(m.Files))
	for _, entry := range m.Files {
		if !validFilePath(entry.Path) || metadata(entry.Path) || !isHex(entry.SHA256, 64) ||
			entry.Size < 0 || entry.Size == math.MaxInt64 {
			return Verified{}, nil, fmt.Errorf("invalid signed entry for %q", entry.Path)
		}
		if len(names) != 0 && names[len(names)-1] >= entry.Path {
			return Verified{}, nil, fmt.Errorf("signed file paths must be unique and sorted at %q", entry.Path)
		}
		names = append(names, entry.Path)
	}
	if !slices.Contains(names, "index.html") {
		return Verified{}, nil, errors.New("signed release is missing the homepage (index.html)")
	}
	for _, entry := range m.Files {
		if err := verifyFile(entry, open); err != nil {
			return Verified{}, nil, fmt.Errorf("verify %q: %w", entry.Path, err)
		}
	}
	return Verified{Site: m.Site, ID: id, SourceRevision: m.SourceRevision, FileCount: len(names)}, names, nil
}

func verifyFile(entry file, open func(string) (io.ReadCloser, error)) error {
	in, err := open(entry.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	digest, size, err := hashFile(io.LimitReader(in, entry.Size+1))
	if err != nil {
		return err
	}
	if digest != entry.SHA256 || size != entry.Size {
		return errors.New("content differs from the signed release")
	}
	return nil
}
