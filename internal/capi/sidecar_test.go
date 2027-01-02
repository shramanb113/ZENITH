package capi

import "testing"

// Removing an empty collection must leave collections whose names share its prefix.
func TestSidecarNames(t *testing.T) {
	for _, s := range []string{"", ".wal", ".wal.old-000001", ".lock", ".ann", ".ann.tmp", ".tmp", ".seg-000001", ".seg-000001.tmp"} {
		if !sidecar.MatchString(s) {
			t.Errorf("%q is the collection's own file", s)
		}
	}
	for _, s := range []string{"-copy", ".copy", ".zdb", "-copy.wal", ".copy.lock"} {
		if sidecar.MatchString(s) {
			t.Errorf("%q belongs to another collection", s)
		}
	}
}
