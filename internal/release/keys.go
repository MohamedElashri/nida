package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/MohamedElashri/nida/internal/safepath"
)

const maxKeyFileSize = 8 << 10

// GenerateKey writes an Ed25519 private key and returns the public key in PEM.
func GenerateKey(name string) ([]byte, error) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return nil, err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(name)
	root, err := safepath.OpenDirectory(dir, dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base := filepath.Base(name)
	file, err := root.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	encodeErr := pem.Encode(file, &pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	if err := errors.Join(encodeErr, file.Close()); err != nil {
		return nil, errors.Join(err, root.Remove(base))
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}), nil
}

// OpenSigner loads a key stored outside the inputs and publication tree.
func OpenSigner(siteRoot, keyPath, siteURL, revision string) (*Signer, error) {
	site, err := parseSiteURL(siteURL)
	if err != nil {
		return nil, err
	}
	if revision != "" && !isHex(revision, 40) && !isHex(revision, 64) {
		return nil, errors.New("source revision must be a full lowercase Git commit ID")
	}
	rootInfo, err := os.Stat(siteRoot)
	if err != nil {
		return nil, err
	}
	canonicalKey, err := filepath.EvalSymlinks(keyPath)
	if err != nil {
		return nil, err
	}
	canonicalKey, err = filepath.Abs(canonicalKey)
	if err != nil {
		return nil, err
	}
	for dir := filepath.Dir(canonicalKey); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if os.SameFile(rootInfo, info) {
			return nil, errors.New("store the signing key outside the site root")
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	der, err := readKey(canonicalKey, "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse signing key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("signing key must be an Ed25519 private key")
	}
	return &Signer{
		key:            key,
		site:           site.String(),
		revision:       revision,
		keyBytesDigest: sha256Hex(der),
	}, nil
}

// ReadPublicKey reads a caller-supplied Ed25519 trust anchor.
func ReadPublicKey(name string) (ed25519.PublicKey, error) {
	der, err := readKey(name, "PUBLIC KEY")
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("verification key must be an Ed25519 public key")
	}
	return key, nil
}

func readKey(name, kind string) ([]byte, error) {
	file, err := safepath.OpenFile(filepath.Dir(name), name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if kind == "PRIVATE KEY" && runtime.GOOS != "windows" {
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if info.Mode().Perm()&0o077 != 0 {
			return nil, errors.New("signing key must be private to its owner (use mode 0600)")
		}
	}
	data, err := readLimited(file, maxKeyFileSize)
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != kind || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("expected a PEM %s", kind)
	}
	return block.Bytes, nil
}
