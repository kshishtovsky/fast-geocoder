package index

import "sort"

// sortLeafEntries sorts entries by Hilbert value, breaking ties
// by original polygon index to keep the order deterministic.
func sortLeafEntries(es []leafEntry) {
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].hilbert != es[j].hilbert {
			return es[i].hilbert < es[j].hilbert
		}
		return es[i].origIdx < es[j].origIdx
	})
}
