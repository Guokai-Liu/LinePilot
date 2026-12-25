package linepilot

import (
	"fmt"
	"math"
	"sort"
	"time"
	_ "time/tzdata"
)

func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		name = "Asia/Shanghai"
	}
	return time.LoadLocation(name)
}

func parseTimeValue(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid RFC3339 time %q: %w", s, err)
	}
	return t.UTC(), nil
}

func relativeMinFloor(anchor, t time.Time) int {
	return int(math.Floor(t.Sub(anchor).Minutes()))
}

func timeAtRelative(anchor time.Time, minutes int) string {
	return anchor.Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
}

func weekdayBit(wd time.Weekday) int {
	return 1 << ((int(wd) + 6) % 7) // Monday=bit0 ... Sunday=bit6
}

func mergeWindows(windows [][2]int) [][2]int {
	if len(windows) == 0 {
		return windows
	}
	sort.Slice(windows, func(i, j int) bool { return windows[i][0] < windows[j][0] })
	out := [][2]int{windows[0]}
	for _, w := range windows[1:] {
		last := &out[len(out)-1]
		if w[0] <= last[1] {
			if w[1] > last[1] {
				last[1] = w[1]
			}
			continue
		}
		out = append(out, w)
	}
	return out
}

func subtractInterval(windows [][2]int, a, b int) [][2]int {
	if b <= a {
		return windows
	}
	out := make([][2]int, 0, len(windows)+1)
	for _, w := range windows {
		if w[1] <= a || w[0] >= b {
			out = append(out, w)
			continue
		}
		if w[0] < a {
			out = append(out, [2]int{w[0], a})
		}
		if w[1] > b {
			out = append(out, [2]int{b, w[1]})
		}
	}
	return out
}

func intPtr(v int) *int { return &v }

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func normalizeResponseTime(s string) string {
	t, err := parseTimeValue(s)
	if err != nil {
		return s
	}
	return t.UTC().Format(time.RFC3339)
}

func addWorkingDays(t time.Time, n int, loc *time.Location, mask int) time.Time {
	if n == 0 {
		return t
	}
	step := 1
	if n < 0 {
		step = -1
		n = -n
	}
	for i := 0; i < n; {
		t = t.AddDate(0, 0, step)
		if mask&weekdayBit(t.In(loc).Weekday()) != 0 {
			i++
		}
	}
	return t
}

func subtractWorkingDays(t time.Time, n int, loc *time.Location, mask int) time.Time {
	return addWorkingDays(t, -n, loc, mask)
}
