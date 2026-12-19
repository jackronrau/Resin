package nodelist

import (
	"cmp"
	"slices"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/service"
)

func sortByQuality(nodes []service.NodeSummary, summaries map[string]store.Summary, sorting api.Sorting) bool {
	desc := sorting.SortOrder == "desc"
	var compare func(store.Summary, store.Summary) int
	switch sorting.SortBy {
	case "quality_score":
		compare = func(a, b store.Summary) int {
			return compareNullable(a.Score, b.Score, desc, cmp.Compare[int])
		}
	case "quality_usage":
		compare = func(a, b store.Summary) int {
			return compareNullable(a.Usage, b.Usage, desc, compareUsage)
		}
	case "quality_native":
		compare = func(a, b store.Summary) int {
			return compareNullable(a.Native, b.Native, desc, compareNative)
		}
	default:
		return false
	}

	slices.SortFunc(nodes, func(a, b service.NodeSummary) int {
		if order := compare(summaries[a.EgressIP], summaries[b.EgressIP]); order != 0 {
			return order
		}
		return cmp.Compare(a.NodeHash, b.NodeHash)
	})
	return true
}

func compareNullable[T any](a, b *T, desc bool, compare func(T, T) int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case desc:
		return compare(*b, *a)
	default:
		return compare(*a, *b)
	}
}

func compareUsage(a, b string) int {
	return cmp.Compare(slices.Index(store.ValidUsages, a), slices.Index(store.ValidUsages, b))
}

func compareNative(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}
