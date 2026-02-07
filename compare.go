package migrunner

import "github.com/aak1247/gversions"

// CompareFunc compares two version strings.
//
// It should return:
//   - <0 if a < b
//   - 0 if a == b
//   - >0 if a > b
//
// By default, migrunner uses gversions.Compare.
type CompareFunc func(a, b string) int

func normalizeCompare(compare CompareFunc) CompareFunc {
	if compare == nil {
		return gversions.Compare
	}
	return compare
}
