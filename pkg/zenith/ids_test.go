package zenith_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestIDs_ListsSortedAndFiltersByPrefix(t *testing.T) {
	ctx := context.Background()
	db, _ := zenith.Open(":memory:", zenith.WithBM25Only())
	defer db.Close()
	db.AddBatch(ctx, map[string]string{"b/2": "x y", "a/1": "x y", "b/1": "x y", "c": "x y"})

	if got := db.IDs(""); !reflect.DeepEqual(got, []string{"a/1", "b/1", "b/2", "c"}) {
		t.Errorf("IDs(\"\") = %v", got)
	}
	if got := db.IDs("b/"); !reflect.DeepEqual(got, []string{"b/1", "b/2"}) {
		t.Errorf("IDs(b/) = %v", got)
	}
	db.Delete(ctx, "b/1")
	if got := db.IDs("b/"); !reflect.DeepEqual(got, []string{"b/2"}) {
		t.Errorf("after delete IDs(b/) = %v", got)
	}
	if got := db.IDs("zzz"); len(got) != 0 {
		t.Errorf("no match = %v", got)
	}
}
