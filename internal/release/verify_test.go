package release

import (
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyURLChecksServedFiles(t *testing.T) {
	root := t.TempDir()
	published := []struct{ path, body string }{
		{"index.html", "home"},
		{"مقال/index.html", "article"},
		{"icon #.txt", "asset"},
	}
	for _, entry := range published {
		path := filepath.Join(root, filepath.FromSlash(entry.path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(entry.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	static := http.StripPrefix("/nida", http.FileServer(http.Dir(root)))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nida/icon #.txt" {
			if _, err := os.Stat(filepath.Join(root, "redirect")); err == nil {
				http.Redirect(w, r, "/outside", http.StatusFound)
				return
			}
		}
		static.ServeHTTP(w, r)
	})
	client := &http.Client{Transport: testTransport{handler}}
	site := "https://example.com/nida/"

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	signer := Signer{key: private, site: site}
	body, sig, id, err := signer.Sign(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(ManifestPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(SignaturePath, sig, 0o644); err != nil {
		t.Fatal(err)
	}

	verified, err := VerifyURL(t.Context(), strings.TrimSuffix(site, "/"), id, public, client)
	if err != nil || verified.FileCount != len(published) || verified.ID != id {
		t.Fatalf("VerifyURL = %+v, %v", verified, err)
	}
	if err := dir.WriteFile("مقال/index.html", []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyURL(t.Context(), site, id, public, client); err == nil || !strings.Contains(err.Error(), "content differs") {
		t.Fatalf("VerifyURL for changed page = %v", err)
	}
	if err := dir.WriteFile("redirect", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyURL(t.Context(), site, id, public, client); err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("VerifyURL for redirected asset = %v", err)
	}
}

func TestVerifyRequiresSignedHomepage(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const site = "https://example.com/"
	body := `{"version":1,"site":"https://example.com/","files":[]}`
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(private, signedMessage([]byte(body))))
	open := func(name string) (io.ReadCloser, error) {
		switch name {
		case ManifestPath:
			return io.NopCloser(strings.NewReader(body)), nil
		case SignaturePath:
			return io.NopCloser(strings.NewReader(signature)), nil
		default:
			t.Fatalf("unexpected attempt to open %q", name)
			return nil, os.ErrNotExist
		}
	}
	if _, _, err := verify(site, "", public, open); err == nil || !strings.Contains(err.Error(), "missing the homepage") {
		t.Fatalf("verify empty signed manifest: %v", err)
	}
}

type testTransport struct{ handler http.Handler }

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, req)
	return recorder.Result(), nil
}
