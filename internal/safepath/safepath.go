package safepath

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func CleanRelative(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return value
	}
	return filepath.Clean(value)
}

func ValidateRelative(field, value string, allowDot bool) error {
	value = CleanRelative(value)
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	if filepath.IsAbs(value) {
		return fmt.Errorf("%s must be relative", field)
	}
	if value == "." && !allowDot {
		return fmt.Errorf("%s must not resolve to the current directory", field)
	}
	if Escapes(value) {
		return fmt.Errorf("%s must not escape its root", field)
	}
	return nil
}

// Escapes reports whether a relative path leads outside its root: it is
// "..", starts with "../", or is absolute.
func Escapes(rel string) bool {
	rel = filepath.Clean(filepath.FromSlash(rel))
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
}

func Join(root, relative string) (string, error) {
	if strings.TrimSpace(relative) == "" {
		return "", fmt.Errorf("relative path is required")
	}
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("absolute path %q is not allowed", relative)
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root %q: %w", root, err)
	}

	cleanRel := filepath.Clean(filepath.FromSlash(relative))
	if Escapes(cleanRel) {
		return "", fmt.Errorf("path %q escapes root %q", relative, absRoot)
	}

	joined := filepath.Join(absRoot, cleanRel)
	relToRoot, err := filepath.Rel(absRoot, joined)
	if err != nil {
		return "", fmt.Errorf("check path %q under %q: %w", joined, absRoot, err)
	}
	if Escapes(relToRoot) {
		return "", fmt.Errorf("path %q escapes root %q", relative, absRoot)
	}

	return joined, nil
}

func RejectSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refuse symlink path %q", path)
	}
	return nil
}

func EnsureNoSymlinkPath(root, path string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve root %q: %w", root, err)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", path, err)
	}

	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return fmt.Errorf("check path %q under %q: %w", absPath, absRoot, err)
	}
	if Escapes(rel) {
		return fmt.Errorf("path %q escapes root %q", absPath, absRoot)
	}
	if err := RejectSymlink(absRoot); err != nil && !os.IsNotExist(err) {
		return err
	}
	if rel == "." {
		return nil
	}

	current := absRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		if err := RejectSymlink(current); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
	}
	return nil
}

// openRootPath checks policy before using root-relative operations to contain
// the actual I/O if a path component changes after the check.
func openRootPath(root, path string) (*os.Root, string, error) {
	if err := EnsureNoSymlinkPath(root, path); err != nil {
		return nil, "", err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, "", err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return nil, "", err
	}
	handle, err := os.OpenRoot(absRoot)
	return handle, rel, err
}

// OpenFile opens a regular source file under root.
func OpenFile(root, path string) (*os.File, error) {
	handle, rel, err := openRootPath(root, path)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	info, err := handle.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refuse non-regular file %q", path)
	}
	return handle.Open(rel)
}

func ReadFile(root, path string) ([]byte, error) {
	file, err := OpenFile(root, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func WriteFile(root, path string, data []byte) error {
	handle, rel, err := openRootPath(root, path)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.WriteFile(rel, data, 0o644)
}

// CopyFile copies a regular source file between two roots, creating the
// destination directory as needed.
func CopyFile(srcRoot, src, dstRoot, dst string) error {
	in, err := OpenFile(srcRoot, src)
	if err != nil {
		return fmt.Errorf("open source file %q: %w", src, err)
	}
	defer in.Close()
	handle, rel, err := openRootPath(dstRoot, dst)
	if err != nil {
		return fmt.Errorf("check output file %q: %w", dst, err)
	}
	defer handle.Close()
	if err := handle.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return fmt.Errorf("create output directory for %q: %w", dst, err)
	}
	out, err := handle.Create(rel)
	if err != nil {
		return fmt.Errorf("create output file %q: %w", dst, err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("copy %q to %q: %w", src, dst, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close output file %q: %w", dst, closeErr)
	}
	return nil
}
