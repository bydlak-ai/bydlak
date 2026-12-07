package fixture

import "sort"

type Window struct{ Start, End int }

func MergeWindows(windows []Window) []Window {
	sort.Slice(windows, func(i, j int) bool { return windows[i].Start < windows[j].Start })
	var merged []Window
	for _, w := range windows {
		if w.Start >= w.End {
			continue
		}
		if len(merged) == 0 || w.Start > merged[len(merged)-1].End {
			merged = append(merged, w)
		} else if w.End > merged[len(merged)-1].End {
			merged[len(merged)-1].End = w.End
		}
	}
	return merged
}
