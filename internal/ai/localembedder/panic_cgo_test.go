//go:build cgo

package localembedder

import (
	"context"
	"image"
	"image/color"
	"testing"
)

// brokenImage panics when its pixels are read.
type brokenImage struct{ image.Image }

func (brokenImage) At(int, int) color.Color { panic("broken image") }

// Both batch calls run the model on goroutines of their own. The panics here
// are ordinary Go panics: a nil-pointer fault can corrupt the heap on some
// Windows CPUs (golang/go#81238).
func TestAPanicOnABatchGoroutineIsAnError(t *testing.T) {
	ctx := context.Background()
	t.Run("text", func(t *testing.T) {
		e, err := New()
		if err != nil {
			t.Skip(err)
		}
		broken := *e
		broken.window = 0 // the tokenizer slices out of range
		broken.gpu = nil  // the CPU slots, whatever the machine has
		for range 2 {     // the model's slots are free again
			if _, err := broken.EmbedBatch(ctx, []string{"a", "b", "c"}); err == nil {
				t.Fatal("want an error")
			}
		}
	})
	t.Run("image", func(t *testing.T) {
		c := &CLIPEmbedder{spec: VisualSpec{ImageSize: 4, Dims: 4,
			ImageMean: [3]float32{.5, .5, .5}, ImageStd: [3]float32{.5, .5, .5}}}
		if _, err := c.EmbedImage(ctx, brokenImage{image.NewRGBA(image.Rect(0, 0, 4, 4))}); err == nil {
			t.Fatal("want an error")
		}
	})
}
