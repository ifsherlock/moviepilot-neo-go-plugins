package subtitle

import (
	"fmt"
	"path"
	"strings"
)

// VobSubPair contains the positions of the IDX and binary SUB in an asset slice.
type VobSubPair struct{ Index, Data int }

// PairVobSub requires one index and one binary data asset with the same directory
// and stem (case insensitive). Text MicroDVD .sub files are never paired.
func PairVobSub(assets []Asset) ([]VobSubPair, error) {
	type half struct{ index, data []int }
	groups := map[string]*half{}
	var order []string
	for i, a := range assets {
		if a.Format != VobSubIndex && a.Format != VobSub {
			continue
		}
		name := a.OriginalName
		if name == "" {
			name = a.Name
		}
		name = strings.ReplaceAll(name, "\\", "/")
		key := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
		g := groups[key]
		if g == nil {
			g = &half{}
			groups[key] = g
			order = append(order, key)
		}
		if a.Format == VobSubIndex {
			g.index = append(g.index, i)
		} else {
			g.data = append(g.data, i)
		}
	}
	pairs := make([]VobSubPair, 0, len(groups))
	for _, key := range order {
		g := groups[key]
		if len(g.index) != 1 || len(g.data) != 1 {
			return nil, fmt.Errorf("%w: %s", ErrMissingCompanion, key)
		}
		pairs = append(pairs, VobSubPair{Index: g.index[0], Data: g.data[0]})
	}
	return pairs, nil
}
