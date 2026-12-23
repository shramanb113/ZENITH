//go:build !windows

package winrecurse

// Enable does nothing: only Windows needs subtree watches.
func Enable(bool) {}
