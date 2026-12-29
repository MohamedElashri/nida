package pipeline

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"

	"github.com/MohamedElashri/nida/internal/safepath"
)

// ImageVariantCache keeps a bounded set of encoded derivatives. Builds access
// it serially while holding the publication lock for the output directory.
type ImageVariantCache struct {
	entries map[variantKey][]imageVariant
	used    map[variantKey]bool
	bytes   int
	loaded  bool
	dirty   bool
}

type variantKey [sha256.Size]byte

const (
	imageCacheLimit   = 64 << 20
	imageCacheEntries = 4096
	imageCacheFile    = "image-variants"
	imageCacheMaxFile = imageCacheLimit + (8 << 20)
)

// Bump the format version when changing the generated image bytes or record
// layout. The toolchain and x/image version are also part of cache validity.
var imageCacheStamp = sync.OnceValue(func() []byte {
	var version string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "golang.org/x/image" {
				version = dep.Version
				break
			}
		}
	}
	return []byte(fmt.Sprintf("nida image variants v1\n%s %s %s %s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, version))
})

// OpenImageVariantCache opens the per-output cache outside the build journal.
func OpenImageVariantCache(siteRoot, output string) (*os.Root, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	site, err := filepath.EvalSymlinks(siteRoot)
	if err != nil {
		return nil, err
	}
	site, err = filepath.Abs(site)
	if err != nil {
		return nil, err
	}
	target, err := safepath.Join(site, output)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(target))
	path := filepath.Join("nida", "image-variants", fmt.Sprintf("%x", key))
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(cacheDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	return safepath.OpenDirectoryAt(root, path)
}

func imageVariantKey(data []byte, widths []int, encoder ImageEncoder) variantKey {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d/%v%s\x00", encoder.quality, widths, encoder.CacheSuffix(""))
	_, _ = h.Write(data)
	var key variantKey
	h.Sum(key[:0])
	return key
}

// StartBuild tracks the images used by this publication and loads the cache
// on first use. Unreadable or invalid cache data is a miss.
func (c *ImageVariantCache) StartBuild(cache *os.Root) {
	if c.used == nil {
		c.used = make(map[variantKey]bool)
	} else {
		clear(c.used)
	}
	if cache == nil || c.loaded {
		return
	}
	c.loaded = true
	file, err := safepath.OpenAt(cache, imageCacheFile)
	if err != nil {
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < sha256.Size || info.Size() > imageCacheMaxFile {
		return
	}
	// Git checkouts on Unix do not preserve private file permissions.
	// Only read cache files written locally with restricted permissions.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return
	}
	data := make([]byte, int(info.Size()))
	if _, err := io.ReadFull(file, data); err != nil {
		return
	}
	body, expected := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	digest := sha256.Sum256(body)
	if !bytes.Equal(digest[:], expected) {
		return
	}
	body, ok := bytes.CutPrefix(body, imageCacheStamp())
	if !ok {
		return
	}

	entries, size, ok := decodeImageCache(body)
	if ok {
		c.entries = entries
		c.bytes = size
	}
}

// Each entry contains a key and a uint16 variant count. Each variant contains
// a uint16 width and a uint32 payload length, followed by the encoded bytes.
func decodeImageCache(data []byte) (map[variantKey][]imageVariant, int, bool) {
	entries := make(map[variantKey][]imageVariant)
	var payloadSize int
	for len(data) > 0 {
		if len(data) < sha256.Size+2 || len(entries) >= imageCacheEntries {
			return nil, 0, false
		}
		key := variantKey(data[:sha256.Size])
		count := int(binary.LittleEndian.Uint16(data[sha256.Size:]))
		data = data[sha256.Size+2:]
		if _, exists := entries[key]; exists || count > MaxImageDimension || count > len(data)/6 {
			return nil, 0, false
		}
		variants := make([]imageVariant, 0, count)
		width := 0
		for range count {
			if len(data) < 6 {
				return nil, 0, false
			}
			nextWidth := int(binary.LittleEndian.Uint16(data))
			size := int(binary.LittleEndian.Uint32(data[2:]))
			data = data[6:]
			if nextWidth <= width || nextWidth > MaxImageDimension || size <= 0 ||
				size > len(data) || size > imageCacheLimit-payloadSize {
				return nil, 0, false
			}
			payload := make([]byte, size)
			copy(payload, data[:size])
			variants = append(variants, imageVariant{width: nextWidth, data: payload})
			payloadSize += size
			width = nextWidth
			data = data[size:]
		}
		entries[key] = variants
	}
	return entries, payloadSize, true
}

// Save writes a checksummed snapshot atomically. A cache write failure cannot
// invalidate the publication, so callers may ignore the error.
func (c *ImageVariantCache) Save(cache *os.Root) error {
	if c.used != nil {
		for key, variants := range c.entries {
			if c.used[key] {
				continue
			}
			for _, variant := range variants {
				c.bytes -= cap(variant.data)
			}
			delete(c.entries, key)
			c.dirty = true
		}
	}
	if cache == nil || !c.dirty {
		return nil
	}
	const temporary = imageCacheFile + ".next"
	if err := cache.Remove(temporary); err != nil && !os.IsNotExist(err) {
		return err
	}
	file, err := cache.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer cache.Remove(temporary)

	err = c.write(file)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := cache.Rename(temporary, imageCacheFile); err != nil {
		return err
	}
	c.dirty = false
	return nil
}

func (c *ImageVariantCache) write(file io.Writer) error {
	keys := make([]variantKey, 0, len(c.entries))
	for key := range c.entries {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b variantKey) int { return bytes.Compare(a[:], b[:]) })

	checksum := sha256.New()
	writer := bufio.NewWriter(io.MultiWriter(file, checksum))
	if _, err := writer.Write(imageCacheStamp()); err != nil {
		return err
	}
	var header [sha256.Size + 2]byte
	var variantHeader [6]byte
	for _, key := range keys {
		variants := c.entries[key]
		copy(header[:], key[:])
		binary.LittleEndian.PutUint16(header[sha256.Size:], uint16(len(variants)))
		if _, err := writer.Write(header[:]); err != nil {
			return err
		}
		for _, variant := range variants {
			binary.LittleEndian.PutUint16(variantHeader[:], uint16(variant.width))
			binary.LittleEndian.PutUint32(variantHeader[2:], uint32(len(variant.data)))
			if _, err := writer.Write(variantHeader[:]); err != nil {
				return err
			}
			if _, err := writer.Write(variant.data); err != nil {
				return err
			}
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	_, err := file.Write(checksum.Sum(nil))
	return err
}
