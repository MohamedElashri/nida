package pipeline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

func emitFingerprint(rel, source string, data []byte, manifest Manifest, emit EmitFile) error {
	hash := sha256.Sum256(data)
	ext := filepath.Ext(rel)
	fingerprinted := strings.TrimSuffix(rel, ext) + "." + hex.EncodeToString(hash[:4]) + ext
	if err := emit(fingerprinted, source, bytes.NewReader(data)); err != nil {
		return err
	}
	manifest[rel] = fingerprinted
	return nil
}
