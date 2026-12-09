package pipeline

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestImageVariantCachePersistsAndRejectsDamage(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	key := imageVariantKey([]byte("image input"), []int{320}, ImageEncoder{quality: 85})
	payload := []byte{1, 2, 3}
	cache := &ImageVariantCache{
		entries: map[variantKey][]imageVariant{key: {{width: 320, data: payload}}},
		bytes:   len(payload),
		dirty:   true,
	}
	if err := cache.Save(root); err != nil {
		t.Fatal(err)
	}
	var next ImageVariantCache
	next.StartBuild(root)
	if got := next.entries[key]; len(got) != 1 || got[0].width != 320 || !bytes.Equal(got[0].data, payload) {
		t.Fatalf("restored variants = %+v", got)
	}
	if next.dirty {
		t.Fatal("reading the cache marked it for rewriting")
	}

	cached := filepath.Join(dir, imageCacheFile)
	data, err := os.ReadFile(cached)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(cached, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var damaged ImageVariantCache
	damaged.StartBuild(root)
	if len(damaged.entries) != 0 {
		t.Fatal("corrupt cached bytes were accepted")
	}
}

func TestImageVariantCacheDiscardsUnusedEntries(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	keep := imageVariantKey([]byte("keep"), []int{320}, ImageEncoder{quality: 85})
	discard := imageVariantKey([]byte("discard"), []int{320}, ImageEncoder{quality: 85})
	cache := &ImageVariantCache{
		entries: map[variantKey][]imageVariant{
			keep:    {{width: 320, data: []byte{1}}},
			discard: {{width: 320, data: []byte{2}}},
		},
		used:  map[variantKey]bool{keep: true},
		bytes: 2,
	}
	if err := cache.Save(root); err != nil {
		t.Fatal(err)
	}
	var next ImageVariantCache
	next.StartBuild(root)
	if got := next.entries[keep]; len(got) != 1 || got[0].data[0] != 1 || len(next.entries) != 1 || next.bytes != 1 {
		t.Fatalf("cache entries after pruning = %+v, bytes = %d", next.entries, next.bytes)
	}
}
