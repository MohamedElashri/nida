// Package release signs and verifies static site releases.
package release

import (
	"bufio"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MohamedElashri/nida/internal/route"
	"github.com/MohamedElashri/nida/internal/safepath"
)

const (
	ManifestPath    = "nida-release.json"
	SignaturePath   = "nida-release.sig"
	manifestVersion = 1
	maxManifestSize = 16 << 20
	signatureDomain = "nida static site release v1\n"
)

type Signer struct {
	key            ed25519.PrivateKey
	site           string
	revision       string
	keyBytesDigest string
}

type manifest struct {
	Version        int    `json:"version"`
	Site           string `json:"site"`
	SourceRevision string `json:"source_revision,omitempty"`
	Files          []file `json:"files"`
}

type file struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (s *Signer) Sign(root *os.Root) (body, signature []byte, id string, err error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, nil, "", err
	}
	if !slices.Contains(files, "index.html") {
		return nil, nil, "", errors.New("site release must contain a homepage (index.html)")
	}
	m := manifest{Version: manifestVersion, Site: s.site, SourceRevision: s.revision, Files: make([]file, 0, len(files))}
	input := bufio.NewReaderSize(nil, maxKeyFileSize)
	for _, name := range files {
		in, err := safepath.OpenAt(root, filepath.FromSlash(name))
		if err != nil {
			return nil, nil, "", err
		}
		input.Reset(in)
		digest, size, hashErr := s.hashOutputFile(input)
		if err := errors.Join(hashErr, in.Close()); err != nil {
			return nil, nil, "", fmt.Errorf("hash release file %q: %w", name, err)
		}
		m.Files = append(m.Files, file{Path: name, Size: size, SHA256: digest})
	}
	body, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, nil, "", err
	}
	body = append(body, '\n')
	if len(body) > maxManifestSize {
		return nil, nil, "", errors.New("release manifest exceeds 16 MiB")
	}
	sig := ed25519.Sign(s.key, signedMessage(body))
	return body, []byte(base64.StdEncoding.EncodeToString(sig) + "\n"), sha256Hex(body), nil
}

func (s *Signer) hashOutputFile(in *bufio.Reader) (string, int64, error) {
	// Inspect up to one key file's worth of bytes without reading a file twice.
	data, err := in.Peek(maxKeyFileSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", 0, err
	}
	for len(data) > 0 {
		block, rest := pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type == "PRIVATE KEY" && sha256Hex(block.Bytes) == s.keyBytesDigest {
			return "", 0, errors.New("output contains the signing key")
		}
		data = rest
	}
	digest, size, err := hashFile(in)
	if err == nil && digest == s.keyBytesDigest {
		return "", 0, errors.New("output contains the signing key")
	}
	return digest, size, err
}

func signedMessage(body []byte) []byte {
	return append([]byte(signatureDomain), body...)
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func hashFile(in io.Reader) (digest string, size int64, err error) {
	hash := sha256.New()
	size, err = io.Copy(hash, in)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

func listFiles(root *os.Root) ([]string, error) {
	var files []string
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("release contains a non-regular file %q", name)
		}
		if metadata(name) {
			return nil
		}
		if !validFilePath(name) {
			return fmt.Errorf("unsafe release file path %q", name)
		}
		files = append(files, name)
		return nil
	})
	slices.Sort(files)
	return files, err
}

func metadata(name string) bool {
	return name == ManifestPath || name == SignaturePath || name == safepath.PublicationOutputMarker
}

func validFilePath(name string) bool {
	return name != "." && utf8.ValidString(name) && fs.ValidPath(name) &&
		filepath.IsLocal(filepath.FromSlash(name)) && !strings.ContainsRune(name, '\\') &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

func parseSiteURL(value string) (*url.URL, error) {
	site, err := url.Parse(value)
	if err != nil || site.Scheme != "https" || site.Hostname() == "" || site.User != nil ||
		site.ForceQuery || site.RawQuery != "" || strings.Contains(value, "#") {
		return nil, errors.New("release site must be an absolute HTTPS URL without user info, query or fragment")
	}
	if strings.Contains(strings.ToLower(site.EscapedPath()), "%2f") {
		return nil, errors.New("release site base path cannot contain an escaped slash")
	}
	base := strings.TrimSuffix(site.Path, "/") + "/"
	normalized, err := route.Normalize("release site base path", base)
	if err != nil {
		return nil, err
	}
	if normalized != base {
		return nil, errors.New("release site base path must be canonical")
	}
	site.Host = strings.ToLower(site.Host)
	site.Path, site.RawPath = base, ""
	return site, nil
}

func isHex(value string, length int) bool {
	if len(value) != length || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func readLimited(in io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}
