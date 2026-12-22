package safepath

import (
	"encoding/hex"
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

// OpenDirectory opens a directory anchored under root without following links.
func OpenDirectory(root, path string) (*os.Root, error) {
	handle, rel, err := openRootPath(root, path)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	return OpenDirectoryAt(handle, rel)
}

// OpenDirectoryAt pins each directory before descending into it. Checking
// the opened directory's identity closes the window between Lstat and open.
func OpenDirectoryAt(root *os.Root, rel string) (*os.Root, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("unsafe directory path %q", rel)
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		return root.OpenRoot(".")
	}
	current := root
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		next, err := openChildDirectory(current, name)
		if current != root {
			_ = current.Close()
		}
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func openChildDirectory(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("refuse non-directory path %q", name)
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		_ = child.Close()
		return nil, fmt.Errorf("directory changed while opening %q", name)
	}
	return child, nil
}

// OpenAt opens a regular file or directory under an already pinned root.
func OpenAt(root *os.Root, rel string) (*os.File, error) {
	return openAt(root, rel, true)
}

func openAt(root *os.Root, rel string, allowDir bool) (*os.File, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("unsafe file path %q", rel)
	}
	rel = filepath.Clean(rel)
	parent := root
	if dir := filepath.Dir(rel); dir != "." {
		var err error
		parent, err = OpenDirectoryAt(root, dir)
		if err != nil {
			return nil, err
		}
		defer parent.Close()
	}
	name := filepath.Base(rel)
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() && !(allowDir && before.IsDir()) {
		return nil, fmt.Errorf("refuse non-regular file %q", rel)
	}
	file, err := parent.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		_ = file.Close()
		return nil, fmt.Errorf("file changed while opening %q", rel)
	}
	return file, nil
}

// OpenFile opens a regular source file under root.
func OpenFile(root, path string) (*os.File, error) {
	handle, rel, err := openRootPath(root, path)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	return openAt(handle, rel, false)
}

// ReadFileAt reads a regular file beneath an already pinned directory.
func ReadFileAt(root *os.Root, rel string) ([]byte, error) {
	file, err := openAt(root, rel, false)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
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

const (
	PublicationStatePrefix  = ".nida-build-"
	PublicationLockPath     = ".nida-publish.lock"
	PublicationOutputMarker = ".nida-publication"
	PublicationMarker       = "nida publication v1\n"
)

// IsPublicationState reports whether dir contains Nida's ownership marker.
func IsPublicationState(root, dir string) bool {
	return readPublicationMarker(root, dir, "owner", len(PublicationMarker)) == PublicationMarker
}

// PublishedOutputMarker returns the marker of an output with its own
// publication journal. Older publications carry just the ownership string.
func PublishedOutputMarker(root, dir string) string {
	marker := readOutputMarker(root, dir)
	if marker == "" || !IsPublicationState(root, PublicationStatePath(dir)) {
		return ""
	}
	return marker
}

// IsPublishedOutput recognizes a published tree and its matching journal.
// A journal can survive after the old output path is repurposed.
func IsPublishedOutput(root, dir string) bool {
	return validOutputMarker(PublishedOutputMarker(root, dir))
}

// HasPublicationTreeMarker checks the tree itself. For a backup, callers
// must separately verify ownership of the containing publication journal.
func HasPublicationTreeMarker(root, dir string) bool {
	return validOutputMarker(readOutputMarker(root, dir))
}

func readOutputMarker(root, dir string) string {
	const previewSuffixSize = 65 // hexadecimal SHA-256 followed by a newline
	return readPublicationMarker(root, dir, PublicationOutputMarker, len(PublicationMarker)+previewSuffixSize)
}

func validOutputMarker(marker string) bool {
	suffix, ok := strings.CutPrefix(marker, PublicationMarker)
	if suffix == "" {
		return ok
	}
	digest, ok := strings.CutSuffix(suffix, "\n")
	if !ok || len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

// IsGeneratedPublicationDir recognizes directories to skip when walking the
// site root for source files. root, output and dir are absolute paths.
func IsGeneratedPublicationDir(root, output, dir string) bool {
	if dir == output || dir == PublicationStatePath(output) {
		return true
	}
	return strings.HasPrefix(filepath.Base(dir), PublicationStatePrefix) && IsPublicationState(root, dir) ||
		IsPublishedOutput(root, dir)
}

func readPublicationMarker(root, dir, name string, maxSize int) string {
	marker, err := Join(dir, name)
	if err != nil {
		return ""
	}
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(maxSize) {
		return ""
	}
	file, err := OpenFile(root, marker)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(maxSize)+1))
	if err != nil || len(data) > maxSize {
		return ""
	}
	return string(data)
}

// PublicationStatePath is the reserved sibling containing a site's staging
// tree and recovery data. Callers must still validate access to this path.
func PublicationStatePath(output string) string {
	return filepath.Join(filepath.Dir(output), PublicationStatePrefix+filepath.Base(output))
}
