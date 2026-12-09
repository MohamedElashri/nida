package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"slices"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/parallel"
	"github.com/MohamedElashri/nida/internal/safepath"
)

// ImageBatch schedules independent single-variant images together. Its
// caller owns the batch and the output plan. Workers only resize and encode.
type ImageBatch struct {
	opts    EmitOptions
	widths  []int
	quality int
	jobs    []imageJob
	memory  int64
}

const imageBatchBudget = 144 << 20

var errInvalidBundleImage = errors.New("undecodable bundle image")

type imageJob struct {
	rel, source      string
	emit             EmitFile
	data             []byte
	header           image.Config
	widths           []int
	strict, planOnly bool
	key              variantKey
}

func NewImageBatch(cfg config.SiteConfig, opts EmitOptions) *ImageBatch {
	return &ImageBatch{opts: opts, widths: imageTargetWidths(cfg.Pipeline.Images), quality: cfg.Pipeline.Images.Quality}
}

func (b *ImageBatch) AddBundle(root, src, rel string, emit EmitFile) error {
	if !IsImageFile(rel) {
		return nil
	}
	file, err := safepath.OpenFile(root, src)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxImageBytes+1))
	if err != nil {
		return err
	}
	return b.add(data, rel, src, false, b.opts.PlanOnly, emit)
}

func (b *ImageBatch) add(data []byte, rel, source string, strict, planOnly bool, emit EmitFile) error {
	if err := b.opts.ctx().Err(); err != nil {
		return err
	}
	if len(data) > MaxImageBytes {
		if strict {
			return fmt.Errorf("image %q exceeds maximum size of %d bytes", source, MaxImageBytes)
		}
		return nil
	}
	widths := b.widths
	for _, width := range widths {
		if width <= 0 || width > MaxImageDimension {
			return fmt.Errorf("invalid image target width %d", width)
		}
	}
	if b.opts.ReferencedImages != nil {
		widths = slices.DeleteFunc(slices.Clone(widths), func(width int) bool {
			return !b.opts.ReferencedImages[variantName(rel, width)]
		})
	}
	job := imageJob{rel: rel, source: source, emit: emit, data: data, strict: strict, planOnly: planOnly}
	if cache := b.opts.ImageCache; cache != nil {
		job.key = imageVariantKey(data, widths, b.quality)
		if cache.used != nil {
			cache.used[job.key] = true
		}
		if variants, ok := cache.entries[job.key]; ok {
			if err := b.Flush(); err != nil {
				return err
			}
			for _, variant := range variants {
				if err := b.write(job, variant); err != nil {
					return err
				}
			}
			return nil
		}
	}

	header, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ValidDimensions(header.Width, header.Height) {
		if strict {
			return fmt.Errorf("invalid image or dimensions for %q", source)
		}
		return nil
	}
	for _, width := range widths {
		if width < header.Width {
			job.widths = append(job.widths, width)
		}
	}
	job.header = header
	// Keep width-level parallelism for sources that have several variants.
	if planOnly || len(job.widths) != 1 {
		if err := b.Flush(); err != nil {
			return err
		}
		return b.runOne(job)
	}
	memory := job.estimatedMemory()
	if b.memory+memory > imageBatchBudget {
		if err := b.Flush(); err != nil {
			return err
		}
	}
	if memory >= imageBatchBudget {
		return b.runOne(job)
	}
	b.jobs = append(b.jobs, job)
	b.memory += memory
	if len(b.jobs) >= min(4, runtime.GOMAXPROCS(0)) {
		return b.Flush()
	}
	return nil
}

// estimatedMemory covers the compressed source, decoded pixels, the
// resize intermediate, and space to retain the encoded result until emission.
func (j imageJob) estimatedMemory() int64 {
	width, height := int64(j.header.Width), int64(j.header.Height)
	target := int64(j.widths[0])
	return int64(cap(j.data)) + 8*width*height +
		36*height*target + 8*target*max(1, height*target/width)
}

// Flush waits for all admitted jobs and publishes results in source order.
func (b *ImageBatch) Flush() error {
	jobs := b.jobs
	b.jobs, b.memory = nil, 0
	switch len(jobs) {
	case 0:
		return nil
	case 1:
		return b.runOne(jobs[0])
	}
	ctx := b.opts.ctx()
	variants, err := parallel.Map(jobs, func(job imageJob) (imageVariant, error) {
		var out imageVariant
		err := job.run(ctx, b.quality, 1, func(v imageVariant) error {
			out = v
			return nil
		})
		if errors.Is(err, errInvalidBundleImage) {
			err = nil
		}
		return out, err
	})
	if err != nil {
		return err
	}
	for i, variant := range variants {
		if variant.width == 0 {
			continue
		}
		if err := b.publish(jobs[i], func(write func(imageVariant) error) error {
			return write(variant)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (b *ImageBatch) runOne(job imageJob) error {
	err := b.publish(job, func(write func(imageVariant) error) error {
		workers := imageVariantWorkers(job.header.Height, job.widths)
		return job.run(b.opts.ctx(), b.quality, workers, write)
	})
	if errors.Is(err, errInvalidBundleImage) {
		return nil
	}
	return err
}

func (b *ImageBatch) write(job imageJob, variant imageVariant) error {
	if err := b.opts.ctx().Err(); err != nil {
		return err
	}
	return job.emit(variantName(job.rel, variant.width), job.source+" (resized image)", bytes.NewReader(variant.data))
}

func (b *ImageBatch) publish(job imageJob, produce func(func(imageVariant) error) error) error {
	cache := b.opts.ImageCache
	keep := cache != nil && !job.planOnly && len(cache.entries) < imageCacheEntries
	var variants []imageVariant
	var size int
	err := produce(func(variant imageVariant) error {
		if err := b.write(job, variant); err != nil {
			return err
		}
		if keep {
			size += cap(variant.data)
			if size <= imageCacheLimit-cache.bytes {
				variants = append(variants, variant)
			} else {
				keep = false
				variants = nil
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if keep {
		if cache.entries == nil {
			cache.entries = make(map[variantKey][]imageVariant)
		}
		if _, exists := cache.entries[job.key]; !exists {
			cache.entries[job.key] = variants
			cache.bytes += size
			cache.dirty = true
		}
	}
	return nil
}

func (j imageJob) run(ctx context.Context, quality, workers int, write func(imageVariant) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	src, format, err := image.Decode(bytes.NewReader(j.data))
	if err != nil || (format != "jpeg" && format != "png" && format != "gif") {
		if j.strict {
			return fmt.Errorf("cannot resize image %q", j.source)
		}
		return errInvalidBundleImage
	}
	if j.planOnly {
		for _, width := range j.widths {
			if err := write(imageVariant{width: width}); err != nil {
				return err
			}
		}
		return nil
	}
	src = opaqueFastPath(src)
	resize := func(width int) (imageVariant, error) {
		if err := ctx.Err(); err != nil {
			return imageVariant{}, err
		}
		height := max(1, j.header.Height*width/j.header.Width)
		resized := scaleImage(src, width, height)
		if err := ctx.Err(); err != nil {
			return imageVariant{}, err
		}
		var out bytes.Buffer
		if err := Encode(&out, resized, format, quality); err != nil {
			return imageVariant{}, err
		}
		return imageVariant{width: width, data: out.Bytes()}, nil
	}
	for group := range slices.Chunk(j.widths, workers) {
		if len(group) == 1 {
			variant, err := resize(group[0])
			if err != nil {
				return err
			}
			if err := write(variant); err != nil {
				return err
			}
			continue
		}
		variants, err := parallel.Map(group, resize)
		if err != nil {
			return err
		}
		for _, variant := range variants {
			if err := write(variant); err != nil {
				return err
			}
		}
	}
	return nil
}
