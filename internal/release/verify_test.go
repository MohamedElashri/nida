package release

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/testgpg"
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
	site := "https://example.com/nida/"

	testgpg.NewHome(t)
	fingerprint := testgpg.GenerateKey(t, "publisher@example.invalid")
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	signer, err := OpenSigner(t.Context(), root, fingerprint, site, "")
	if err != nil {
		t.Fatal(err)
	}
	body, sig, id, err := signer.Sign(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(ManifestPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile(SignaturePath, sig, 0o644); err != nil {
		t.Fatal(err)
	}

	verified, err := VerifyURL(t.Context(), strings.TrimSuffix(site, "/"), id, fingerprint, &http.Client{Transport: testTransport{static}})
	if err != nil || verified.FileCount != len(published) || verified.ID != id {
		t.Fatalf("VerifyURL = %+v, %v", verified, err)
	}
	checkFailure := func(t *testing.T, want string, serve http.HandlerFunc) {
		t.Helper()
		client := &http.Client{Transport: testTransport{serve}}
		if _, err := VerifyURL(t.Context(), site, id, fingerprint, client); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("VerifyURL error = %v, want %q", err, want)
		}
	}
	t.Run("changed page of the same size", func(t *testing.T) {
		checkFailure(t, "content differs", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/nida/مقال/" {
				_, _ = io.WriteString(w, "changed")
				return
			}
			static.ServeHTTP(w, r)
		})
	})
	t.Run("redirected asset", func(t *testing.T) {
		checkFailure(t, "HTTP 302", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/nida/icon #.txt" {
				http.Redirect(w, r, "/outside", http.StatusFound)
				return
			}
			static.ServeHTTP(w, r)
		})
	})
	t.Run("invalid signature stops before fetching site files", func(t *testing.T) {
		var paths []string
		checkFailure(t, "signature is invalid", func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			if r.URL.Path == "/nida/"+ManifestPath {
				_, _ = w.Write(body)
				_, _ = io.WriteString(w, " ")
				return
			}
			static.ServeHTTP(w, r)
		})
		slices.Sort(paths)
		if want := []string{"/nida/" + ManifestPath, "/nida/" + SignaturePath}; !slices.Equal(paths, want) {
			t.Fatalf("requested paths = %q, want %q", paths, want)
		}
	})
}

func TestVerifyRequiresSignedHomepage(t *testing.T) {
	testgpg.NewHome(t)
	fingerprint := testgpg.GenerateKey(t, "publisher@example.invalid")
	const site = "https://example.com/"
	body := `{"version":1,"site":"https://example.com/","files":[]}`
	signature := testgpg.Run(t, []byte(body), "--local-user", fingerprint, "--output", "-", "--detach-sign")
	open := func(name string) (io.ReadCloser, error) {
		switch name {
		case ManifestPath:
			return io.NopCloser(strings.NewReader(body)), nil
		case SignaturePath:
			return io.NopCloser(bytes.NewReader(signature)), nil
		default:
			t.Fatalf("unexpected attempt to open %q", name)
			return nil, os.ErrNotExist
		}
	}
	if _, _, err := verify(t.Context(), site, "", fingerprint, open); err == nil || !strings.Contains(err.Error(), "missing the homepage") {
		t.Fatalf("verify empty signed manifest: %v", err)
	}
}

func TestValidPGPSignature(t *testing.T) {
	const primary = "0123456789ABCDEF0123456789ABCDEF01234567"
	const subkey = "3333333333333333333333333333333333333333"
	const good = "[GNUPG:] GOODSIG 3333333333333333 publisher@example.invalid\n"
	const valid = "[GNUPG:] VALIDSIG " + subkey + " 2026-01-02 1767312000 0 4 0 22 8 00 " + primary + "\n"
	primaryGood := strings.Replace(good, subkey[24:], primary[24:], 1)
	primaryValid := strings.Replace(valid, subkey, primary, 1)
	for _, tt := range []struct {
		name, status, fingerprint string
		want                      bool
	}{
		{"signing subkey", good + valid, primary, true},
		{"signing primary key", primaryGood + primaryValid, primary, true},
		{"wrong fingerprint", good + valid, subkey, false},
		{"missing primary fingerprint", good + strings.Replace(valid, " "+primary, "", 1), subkey, false},
		{"missing GOODSIG", valid, primary, false},
		{"expired key", strings.Replace(good, "GOODSIG", "EXPKEYSIG", 1) + valid, primary, false},
		{"revoked key", strings.Replace(good, "GOODSIG", "REVKEYSIG", 1) + valid, primary, false},
		{"text mode", good + strings.Replace(valid, " 00 ", " 01 ", 1), primary, false},
		{"missing fingerprint", good + "[GNUPG:] VALIDSIG\n", primary, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := validPGPSignature(tt.status, tt.fingerprint); got != tt.want {
				t.Errorf("validPGPSignature = %t, want %t", got, tt.want)
			}
		})
	}
}

type testTransport struct{ handler http.Handler }

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, req)
	return recorder.Result(), nil
}
