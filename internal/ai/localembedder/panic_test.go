package localembedder

import (
	"context"
	"testing"
	"time"
)

func TestAPanickingBatchAnswersItsCallers(t *testing.T) {
	b := newBatcher(4, func([]string) ([][]float32, error) { panic("gpu") })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 2 {
		if _, err := b.embed(ctx, []string{"a", "b"}); err == nil || ctx.Err() != nil {
			t.Fatalf("err = %v, ctx = %v", err, ctx.Err())
		}
	}
}
