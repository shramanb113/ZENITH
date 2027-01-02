//go:build cgo

package localembedder

import (
	"context"
	"image"
	"testing"
)

// Both batch calls run the model on goroutines of their own.
func TestAPanicOnABatchGoroutineIsAnError(t *testing.T) {
	ctx := context.Background()
	t.Run("text", func(t *testing.T) {
		e, err := New()
		if err != nil {
			t.Skip(err)
		}
		broken := *e
		broken.tok = nil
		broken.gpu = nil // the CPU slots, whatever the machine has
		for range 2 { // the model's slots are free again
			if _, err := broken.EmbedBatch(ctx, []string{"a", "b", "c"}); err == nil {
				t.Fatal("want an error")
			}
		}
	})
	t.Run("image", func(t *testing.T) {
		c := &CLIPEmbedder{spec: VisualSpec{ImageSize: 4, Dims: 4,
			ImageMean: [3]float32{.5, .5, .5}, ImageStd: [3]float32{.5, .5, .5}}}
		if _, err := c.EmbedImage(ctx, image.NewRGBA(image.Rect(0, 0, 4, 4))); err == nil {
			t.Fatal("want an error")
		}
	})
}
