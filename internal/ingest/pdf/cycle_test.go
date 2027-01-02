package pdf

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	lpdf "github.com/shramanb113/ZENITH/internal/thirdparty/pdf"
)

func TestMediaBoxHeightParentCycle(t *testing.T) {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	obj := out.Len()
	out.WriteString("1 0 obj\n<< /Type /Catalog /Parent 1 0 R >>\nendobj\n")
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 2\n0000000000 65535 f \n%010d 00000 n \ntrailer\n<< /Size 2 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", obj, xref)
	r, err := lpdf.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan float64, 1)
	go func() { done <- mediaBoxHeight(r.Trailer().Key("Root")) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not return")
	}
}
