package metrics

import (
	"cmp"
	"slices"
	"time"

	"github.com/gregmushen/mergetop/internal/github"
)

type Win struct {
	TodayStart, TomorrowStart, YesterdayStart, WeekStart, SevenDayStart time.Time
}

func Windows(now time.Time, loc *time.Location) Win {
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	return Win{
		TodayStart:     today,
		TomorrowStart:  today.AddDate(0, 0, 1),
		YesterdayStart: today.AddDate(0, 0, -1),
		WeekStart:      today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)),
		SevenDayStart:  today.AddDate(0, 0, -7),
	}
}

func FetchSince(now time.Time, loc *time.Location) time.Time {
	// Eight calendar days always covers both the prior seven days and this week.
	return Windows(now, loc).TodayStart.AddDate(0, 0, -8)
}

type Snapshot struct {
	OpenedToday, CohortMerged, CohortOpen, CohortClosedUnmerged int
	MergedToday, LastHour, Yesterday, ThisWeek, CurrentOpen     int
	Avg7d                                                       float64
	MergeRate                                                   *float64
	MedianTimeToMerge                                           *time.Duration
	Hourly                                                      [24]int
	RecentlyMerged                                              []github.PR
	PerRepo                                                     []RepoStats
}

type RepoStats struct {
	Repo                                                              string
	OpenedToday, CohortMerged, MergedToday, Open, LastHour, Yesterday int
	MergeRate                                                         *float64
}

func rate(merged, opened int) *float64 {
	if opened == 0 {
		return nil
	}
	r := float64(merged) / float64(opened)
	return &r
}

type key struct {
	repo   string
	number int
}

// Latest returns one PR per repository and number, using the same
// precedence as Compute when the API lists overlap.
func Latest(data []github.RepoData) []github.PR {
	latest, _ := indexPRs(data)
	prs := make([]github.PR, 0, len(latest))
	for _, p := range latest {
		prs = append(prs, p)
	}
	return prs
}

func indexPRs(data []github.RepoData) (map[key]github.PR, map[key]bool) {
	latest := map[key]github.PR{}
	open := map[key]bool{}
	for _, d := range data {
		for i, list := range [][]github.PR{d.Open, d.Created, d.RecentlyClosed} {
			for _, p := range list {
				if p.Repo == "" {
					p.Repo = d.Repo
				}
				k := key{p.Repo, p.Number}
				if i == 0 { // Only the Open list establishes current membership.
					open[k] = true
				}
				if old, ok := latest[k]; !ok || p.UpdatedAt.After(old.UpdatedAt) {
					latest[k] = p
				}
			}
		}
	}
	return latest, open
}

func Compute(data []github.RepoData, now time.Time, loc *time.Location) Snapshot {
	return ComputeRecent(data, now, loc, 5)
}

// ComputeRecent allows taller panes to request more than five merges.
func ComputeRecent(data []github.RepoData, now time.Time, loc *time.Location, limit int) Snapshot {
	w := Windows(now, loc)
	stats := map[string]*RepoStats{}
	for _, d := range data {
		stats[d.Repo] = &RepoStats{Repo: d.Repo}
	}
	latest, open := indexPRs(data)

	var s Snapshot
	var durations []time.Duration
	prior := 0
	today := func(t time.Time) bool { return !t.Before(w.TodayStart) && t.Before(w.TomorrowStart) }
	for k, p := range latest {
		r := stats[p.Repo]
		if r == nil {
			r = &RepoStats{Repo: p.Repo}
			stats[p.Repo] = r
		}
		if open[k] && p.State == "open" {
			s.CurrentOpen++
			r.Open++
		}
		t := p.CreatedAt
		if today(t) {
			s.OpenedToday++
			r.OpenedToday++
			s.Hourly[t.In(loc).Hour()]++
			switch {
			case p.Merged():
				s.CohortMerged++
				r.CohortMerged++
			case p.State == "open":
				s.CohortOpen++
			default:
				s.CohortClosedUnmerged++
			}
		}
		if t.After(now.Add(-time.Hour)) && !t.After(now) {
			s.LastHour++
			r.LastHour++
		}
		if !t.Before(w.WeekStart) && !t.After(now) {
			s.ThisWeek++
		}
		if !t.Before(w.SevenDayStart) && t.Before(w.TodayStart) {
			prior++
			if !t.Before(w.YesterdayStart) {
				s.Yesterday++
				r.Yesterday++
			}
		}
		if p.Merged() {
			if today(*p.MergedAt) {
				s.MergedToday++
				r.MergedToday++
			}
			if !p.MergedAt.After(now) {
				s.RecentlyMerged = append(s.RecentlyMerged, p)
				if !p.MergedAt.Before(w.SevenDayStart) {
					durations = append(durations, p.MergedAt.Sub(t))
				}
			}
		}
	}

	s.Avg7d = float64(prior) / 7
	s.MergeRate = rate(s.CohortMerged, s.OpenedToday)
	if n := len(durations); n > 0 {
		slices.Sort(durations)
		mid := durations[n/2]
		if n%2 == 0 {
			lo := durations[n/2-1]
			mid = lo + (mid-lo)/2
		}
		s.MedianTimeToMerge = &mid
	}
	slices.SortFunc(s.RecentlyMerged, func(a, b github.PR) int {
		return cmp.Or(b.MergedAt.Compare(*a.MergedAt), cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Number, b.Number))
	})
	s.RecentlyMerged = s.RecentlyMerged[:min(len(s.RecentlyMerged), max(0, limit))]
	for _, r := range stats {
		r.MergeRate = rate(r.CohortMerged, r.OpenedToday)
		s.PerRepo = append(s.PerRepo, *r)
	}
	slices.SortFunc(s.PerRepo, func(a, b RepoStats) int {
		return cmp.Or(cmp.Compare(b.OpenedToday, a.OpenedToday), cmp.Compare(b.MergedToday, a.MergedToday), cmp.Compare(a.Repo, b.Repo))
	})
	return s
}
