package server

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
)

// Windows cannot rename a directory while a response file inside it is open.
// Detach each response from the output tree while the snapshot is still held.
type detachedSnapshotFS struct{ http.FileSystem }

func (f detachedSnapshotFS) Open(name string) (http.File, error) {
	file, err := f.FileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	if _, buffered := file.(*previewMemoryFile); buffered {
		return file, nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		// FileServer only uses this metadata to resolve the regular index.
		return &previewMemoryFile{Reader: bytes.NewReader(nil), info: info}, nil
	}
	// Keep large assets seekable without buffering them in memory. The copy
	// lives outside the output tree and is streamed after the lock is released.
	temp, err := os.CreateTemp("", "nida-preview-*")
	if err != nil {
		return nil, err
	}
	result := &detachedSnapshotFile{File: temp, info: info}
	if _, err := io.Copy(temp, file); err != nil {
		_ = result.Close()
		return nil, err
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		_ = result.Close()
		return nil, err
	}
	return result, nil
}

type detachedSnapshotFile struct {
	*os.File
	info fs.FileInfo
}

func (f *detachedSnapshotFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (f *detachedSnapshotFile) Close() error {
	return errors.Join(f.File.Close(), os.Remove(f.File.Name()))
}
