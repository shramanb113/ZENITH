package gpu

// Best picks the adapter with the most memory of its own, which on a laptop
// with two is the discrete card. It reports false when there is none.
func Best(list []Adapter) (Adapter, bool) {
	var best Adapter
	found := false
	for _, a := range list {
		if !found || a.VideoMemory > best.VideoMemory {
			best, found = a, true
		}
	}
	return best, found
}
