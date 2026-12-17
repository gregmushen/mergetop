package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/gregmushen/mergetop/internal/codex"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/metrics"
	"github.com/gregmushen/mergetop/internal/tui"
)

func report(out io.Writer, cfg config.Config, source tui.Source, usage codex.Source, now time.Time, verbose bool) int {
	loc := cfg.Location
	w := metrics.Windows(now, loc)
	const stamp = "2006-01-02 15:04 MST"
	fmt.Fprintf(out, "mergetop once · %s · window today = %s .. %s\n", now.In(loc).Format("2006-01-02 15:04:05 MST"), w.TodayStart.Format(stamp), w.TomorrowStart.Format(stamp))
	b := tui.Fetch(context.Background(), cfg, source, usage, now, github.Queue{})
	if b.Err != nil {
		writeQueueAndCodex(out, cfg, b, now, usage != nil)
		fmt.Fprintln(out, "errors:", b.Err)
		return 1
	}
	var all []github.RepoData
	var stats []metrics.RepoStats
	views := append([]config.Project{{Name: "All", Repos: cfg.AllRepos()}}, cfg.Projects...)
	width := 9
	for _, v := range views {
		width = max(width, len([]rune(v.Name))+2)
	}
	for i, v := range views {
		var data []github.RepoData
		for _, repo := range v.Repos {
			r := b.Results[repo]
			if r.Err == nil {
				r.Data.Repo = repo
				data = append(data, r.Data)
			}
		}
		s := metrics.Compute(data, now, loc)
		if i == 0 {
			all = data
			stats = s.PerRepo
		}
		fmt.Fprintf(out, "%-*s  opened today %d (merged %d, open %d, closed %d) · merged today %d · last hour %d · yesterday %d · open now %d\n", width, "["+v.Name+"]", s.OpenedToday, s.CohortMerged, s.CohortOpen, s.CohortClosedUnmerged, s.MergedToday, s.LastHour, s.Yesterday, s.CurrentOpen)
	}
	for _, r := range stats {
		fmt.Fprintf(out, "per repo (All): %s opened %d merged-cohort %d merged-today %d open-now %d\n", r.Repo, r.OpenedToday, r.CohortMerged, r.MergedToday, r.Open)
	}
	writeQueueAndCodex(out, cfg, b, now, usage != nil)
	if verbose {
		details(out, metrics.Latest(all), w, loc)
	}
	status := 0
	for _, repo := range views[0].Repos {
		if err := b.Results[repo].Err; err != nil {
			fmt.Fprintf(out, "errors: %s\n", tui.RepoError(repo, err))
			status = 1
		}
	}
	if status == 0 {
		fmt.Fprintln(out, "errors: none")
	}
	return status
}

func writeQueueAndCodex(out io.Writer, cfg config.Config, b tui.Batch, now time.Time, showCodex bool) {
	if cfg.Queue.Enabled() {
		fmt.Fprintln(out, tui.QueueSummary(b.Queue, b.QueueErr, now))
		if b.QueueErr == nil {
			for _, line := range tui.QueueItems(b.Queue) {
				fmt.Fprintln(out, line)
			}
		}
	}
	if showCodex {
		fmt.Fprintln(out, tui.CodexSummary(b.Codex, now, cfg.Location))
	}
}

func details(out io.Writer, prs []github.PR, w metrics.Win, loc *time.Location) {
	slices.SortFunc(prs, func(a, b github.PR) int { return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Number, b.Number)) })
	today := func(t time.Time) bool { return !t.Before(w.TodayStart) && t.Before(w.TomorrowStart) }
	for _, p := range prs {
		if today(p.CreatedAt) {
			state := p.State
			if p.Merged() {
				state = "merged"
			}
			fmt.Fprintf(out, "opened  %s#%d  %s  %s  %s\n", p.Repo, p.Number, state, p.CreatedAt.In(loc).Format("15:04"), p.Author)
		}
	}
	for _, p := range prs {
		if p.Merged() && today(*p.MergedAt) {
			fmt.Fprintf(out, "merged  %s#%d  %s  created %s\n", p.Repo, p.Number, p.MergedAt.In(loc).Format("15:04"), p.CreatedAt.In(loc).Format(time.DateOnly))
		}
	}
}
