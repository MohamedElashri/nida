package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/release"
)

func TestSignedSiteRelease(t *testing.T) {
	root := t.TempDir()
	siteRoot := filepath.Join(root, "site")
	key := filepath.Join(root, "signing.pem")
	public := filepath.Join(root, "publisher.pem")
	const siteURL = "https://example.com/nida/"
	const revision = "0123456789abcdef0123456789abcdef01234567"

	invoke := func(wantError string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := run(&stdout, &stderr, args)
		if wantError == "" {
			if code != 0 {
				t.Fatalf("run %q: %s", args, stderr.String())
			}
			signed := args[0] == "keygen" || args[0] == "verify" || slices.Contains(args, "--sign-key")
			if strings.Contains(stderr.String(), "signed site releases are experimental") != signed {
				t.Fatalf("run %q: unexpected experimental notice in stderr %q", args, stderr.String())
			}
		} else if code == 0 || !strings.Contains(stderr.String(), wantError) {
			t.Fatalf("run %q = %d, stderr %q, want %q", args, code, stderr.String(), wantError)
		}
		return stdout.String()
	}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := invoke("", "help"); !strings.Contains(got, "Signed site releases are experimental") {
		t.Fatalf("missing experimental status in help: %s", got)
	}
	invoke("", "init", siteRoot)
	invoke("", "build", siteRoot, "--base-url", siteURL)
	publicPEM := invoke("", "keygen", key)
	if !strings.HasPrefix(publicPEM, "-----BEGIN PUBLIC KEY-----\n") {
		t.Fatalf("keygen stdout did not start with the public key: %q", publicPEM)
	}
	write(public, publicPEM)
	invoke("exist", "keygen", key)
	insideKey := filepath.Join(siteRoot, "static", "signing.pem")
	invoke("", "keygen", insideKey)
	invoke("outside the site root", "build", siteRoot, "--base-url", siteURL, "--sign-key", insideKey)
	if err := os.Remove(insideKey); err != nil {
		t.Fatal(err)
	}
	invoke("signing key path is required", "build", siteRoot, "--sign-key=")

	build := []string{"build", siteRoot, "--base-url", siteURL, "--sign-key", key, "--source-revision", revision}
	outputDir := filepath.Join(siteRoot, "public")
	verify := []string{"verify", outputDir, "--base-url", siteURL, "--key", public}
	buildSummary := invoke("", build...)
	if !strings.Contains(buildSummary, "Release information "+siteURL+"trust.html\n") {
		t.Fatal("signed build did not print the information page URL")
	}
	_, id, found := strings.Cut(buildSummary, "Signed release ")
	id = strings.TrimSpace(id)
	if !found || len(id) != 64 {
		t.Fatalf("invalid release ID %q", id)
	}
	if got := invoke("", append(verify, "--release", id)...); !strings.Contains(got, "Declared source revision "+revision) {
		t.Fatalf("missing source revision: %s", got)
	}
	if got := invoke("", build...); !strings.Contains(got, id) {
		t.Fatalf("identical build changed release ID from %s: %s", id, got)
	}

	infoPath := filepath.Join(outputDir, release.InformationPath)
	infoPage, err := os.ReadFile(infoPath)
	if err != nil {
		t.Fatal(err)
	}
	publicBlock, _ := pem.Decode([]byte(publicPEM))
	if publicBlock == nil {
		t.Fatal("keygen did not print a public PEM key")
	}
	fingerprint := sha256.Sum256(publicBlock.Bytes)
	for _, want := range []string{
		`href="` + release.ManifestPath + `"`,
		`href="` + release.SignaturePath + `"`,
		hex.EncodeToString(fingerprint[:]),
		"nida verify --key publisher.pub.pem '" + siteURL + "'",
		revision,
	} {
		if !strings.Contains(html.UnescapeString(string(infoPage)), want) {
			t.Fatalf("missing release information matching %q", want)
		}
	}
	write(infoPath, string(infoPage)+"\n<!-- changed -->")
	invoke(`verify "`+release.InformationPath+`": content differs`, verify...)
	write(infoPath, string(infoPage))

	unrelated := filepath.Join(root, "unrelated.pem")
	write(unrelated, invoke("", "keygen", filepath.Join(root, "unrelated-private.pem")))
	invoke("signature is invalid", append(verify, "--key", unrelated)...)
	invoke("release was signed for", append(verify, "--base-url", "https://example.com/elsewhere/")...)

	// A second release signed by the same key can pass only the unpinned check.
	invoke("", append(build, "--source-revision", strings.Repeat("a", 40))...)
	invoke("", verify...)
	invoke("expected", append(verify, "--release", id)...)
	invoke("", build...)

	unlisted := filepath.Join(outputDir, "extra.js")
	write(unlisted, "extra")
	invoke("outside the signed release", verify...)
	if err := os.Remove(unlisted); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(outputDir, "site.css")
	original, err := os.ReadFile(css)
	if err != nil {
		t.Fatal(err)
	}
	write(css, string(original)+"\n/* changed */")
	invoke("content differs", verify...)
	if err := os.Remove(css); err != nil {
		t.Fatal(err)
	}
	invoke("site.css", verify...)
	write(css, string(original))

	for _, artifact := range []struct{ name, producer string }{
		{release.InformationPath, "release information page"},
		{release.ManifestPath, "signed release manifest"},
	} {
		collision := filepath.Join(siteRoot, "static", artifact.name)
		write(collision, "reserved")
		invoke(artifact.producer, build...)
		invoke("", append(verify, "--release", id)...)
		if err := os.Remove(collision); err != nil {
			t.Fatal(err)
		}
	}

	keyContents, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, _ := pem.Decode(keyContents)
	if keyBlock == nil {
		t.Fatal("keygen did not write a PEM key")
	}
	windowsPEM := bytes.ReplaceAll(keyContents, []byte("\n"), []byte("\r\n"))
	for _, contents := range [][]byte{keyContents, keyBlock.Bytes, windowsPEM} {
		copiedKey := filepath.Join(siteRoot, "static", "copied-key.txt")
		write(copiedKey, string(contents))
		invoke("contains the signing key", build...)
		invoke("", append(verify, "--release", id)...)
		if err := os.Remove(copiedKey); err != nil {
			t.Fatal(err)
		}
	}

	// An unsigned preview rebuild publishes a fresh tree and drops old proof.
	opts := commandOptions{siteRoot: siteRoot, baseURL: siteURL}
	cfg, _, err := loadCommandConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	if output.CanServePublished(siteRoot, outputDir, cfg) {
		t.Fatal("serve can reuse a signed production tree as a preview")
	}
	if _, err := rebuildSite(opts, buildResult{cfg: cfg}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{release.InformationPath, release.ManifestPath, release.SignaturePath} {
		if _, err := os.Stat(filepath.Join(outputDir, name)); !os.IsNotExist(err) {
			t.Fatalf("stale signed release file %s: %v", name, err)
		}
	}
	invoke("open "+release.ManifestPath, verify...)
}
