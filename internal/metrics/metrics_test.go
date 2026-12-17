package metrics

import (
	"testing"
	"time"

	"github.com/gregmushen/mergetop/internal/github"
)

func pacific(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestCompute(t *testing.T) {
	loc := pacific(t)
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, loc)
	w := Windows(now, loc)
	if !w.WeekStart.Equal(w.TodayStart) || !FetchSince(now, loc).Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, loc)) {
		t.Fatal(w)
	}
	stale := github.PR{Repo: "o/z", Number: 1, State: "open", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute)}
	merged := stale
	merged.State = "closed"
	merged.UpdatedAt = now
	merged.MergedAt = &now
	open := github.PR{Repo: "o/z", Number: 2, State: "open", CreatedAt: now}
	closed := github.PR{Repo: "o/z", Number: 3, State: "closed", CreatedAt: w.TodayStart}
	yesterday := github.PR{Repo: "o/a", Number: 1, State: "closed", CreatedAt: w.YesterdayStart, MergedAt: &w.TodayStart}
	old := github.PR{Repo: "o/a", Number: 2, State: "open", CreatedAt: w.SevenDayStart}
	a := github.RepoData{Repo: "o/a", RecentlyClosed: []github.PR{yesterday}, Open: []github.PR{old}}
	z := github.RepoData{Repo: "o/z", Created: []github.PR{stale, open, closed}, Open: []github.PR{stale, open}}
	s := Compute([]github.RepoData{a, z, {Repo: "o/z", RecentlyClosed: []github.PR{merged}}, z, a, {Repo: "o/b"}, {Repo: "o/0"}}, now, loc)
	if s.OpenedToday != 3 || s.CohortMerged != 1 || s.CohortOpen != 1 || s.CohortClosedUnmerged != 1 || s.MergedToday != 2 || s.CurrentOpen != 2 || s.LastHour != 1 || s.Yesterday != 1 || s.ThisWeek != 3 || s.Avg7d != 2.0/7 || s.MergeRate == nil || *s.MergeRate != 1.0/3 {
		t.Fatalf("%+v", s)
	}
	if len(s.PerRepo) != 4 || s.PerRepo[2].Repo != "o/0" || s.PerRepo[3].Repo != "o/b" {
		t.Fatal(s.PerRepo)
	}
	first, second := s.PerRepo[0], s.PerRepo[1]
	if first.Repo != "o/z" || first.OpenedToday != 3 || first.CohortMerged != 1 || first.MergedToday != 1 || first.Open != 1 || first.LastHour != 1 || first.MergeRate == nil || *first.MergeRate != 1.0/3 {
		t.Fatal(first)
	}
	if second.Repo != "o/a" || second.OpenedToday != 0 || second.MergedToday != 1 || second.Yesterday != 1 || second.Open != 1 || second.MergeRate != nil {
		t.Fatal(second)
	}
	if s.MedianTimeToMerge == nil || *s.MedianTimeToMerge != 12*time.Hour {
		t.Fatal(s.MedianTimeToMerge)
	}
}

func TestDST(t *testing.T) {
	loc := pacific(t)
	for _, tc := range []struct {
		month                time.Month
		day, hours, one, two int
	}{
		{time.March, 8, 23, 1, 0}, {time.November, 1, 25, 2, 1},
	} {
		start := time.Date(2026, tc.month, tc.day, 0, 0, 0, 0, loc)
		end := start.Add(time.Duration(tc.hours) * time.Hour)
		now := end.Add(-time.Second).UTC()
		w := Windows(now, loc)
		if !w.TodayStart.Equal(start) || !w.TomorrowStart.Equal(end) || !w.WeekStart.Equal(start.AddDate(0, 0, -6)) {
			t.Fatal(w)
		}
		d := github.RepoData{Repo: "o/a"}
		for i := -1; i <= tc.hours; i++ {
			d.Created = append(d.Created, github.PR{Number: i + 2, State: "open", CreatedAt: start.Add(time.Duration(i) * time.Hour).UTC()})
		}
		s := Compute([]github.RepoData{d}, now, loc)
		if s.OpenedToday != tc.hours || s.Yesterday != 1 || s.Hourly[0] != 1 || s.Hourly[1] != tc.one || s.Hourly[2] != tc.two || s.Hourly[23] != 1 {
			t.Fatal(s)
		}
	}
}

func TestMidnight(t *testing.T) {
	loc := pacific(t)
	midnight := time.Date(2026, 11, 2, 0, 0, 0, 0, loc)
	before := midnight.Add(-time.Second)
	data := []github.RepoData{{Repo: "o/a", Created: []github.PR{{Number: 1, State: "open", CreatedAt: before}}}}
	a, b := Compute(data, before, loc), Compute(data, midnight.Add(time.Second), loc)
	if a.OpenedToday != 1 || a.MergeRate == nil || *a.MergeRate != 0 || a.Yesterday != 0 || a.MedianTimeToMerge != nil || a.CurrentOpen != 0 {
		t.Fatal(a)
	}
	if b.OpenedToday != 0 || b.MergeRate != nil || b.Yesterday != 1 || b.LastHour != 1 || b.ThisWeek != 0 {
		t.Fatal(b)
	}
}

func TestMedianAndRecent(t *testing.T) {
	now := time.Date(2026, 5, 8, 12, 0, 0, 0, time.UTC)
	start := Windows(now, time.UTC).SevenDayStart
	d := github.RepoData{Repo: "o/a"}
	for i, at := range []time.Time{start.Add(-time.Second), start, now.Add(-4 * time.Hour), now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), now.Add(-time.Hour), now} {
		d.RecentlyClosed = append(d.RecentlyClosed, github.PR{Number: i + 1, State: "closed", CreatedAt: at.Add(-time.Duration(i+1) * time.Hour), MergedAt: &at})
	}
	s := Compute([]github.RepoData{d}, now, time.UTC)
	if s.MedianTimeToMerge == nil || *s.MedianTimeToMerge != 270*time.Minute || len(s.RecentlyMerged) != 5 {
		t.Fatal(s)
	}
	for i, p := range s.RecentlyMerged {
		if p.Number != 7-i {
			t.Fatal(s.RecentlyMerged)
		}
	}
	d.RecentlyClosed = d.RecentlyClosed[:6]
	s = Compute([]github.RepoData{d}, now, time.UTC)
	if s.MedianTimeToMerge == nil || *s.MedianTimeToMerge != 4*time.Hour {
		t.Fatal(s)
	}
}
