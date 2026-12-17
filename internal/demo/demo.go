package demo

import (
	"context"
	"math/rand"
	"time"

	"github.com/gregmushen/mergetop/internal/codex"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/metrics"
)

const failing = "demo-org/worker"

func CodexUsage(now time.Time, loc *time.Location) codex.Usage {
	day := metrics.Windows(now, loc).TodayStart
	return codex.Usage{
		DayStart:  day,
		Today:     &codex.Totals{Total: 12800, Input: 11000, Cached: 8000, Output: 1800},
		LimitAt:   now.Add(-2 * time.Minute),
		Primary:   &codex.Limit{UsedPercent: 24, WindowMinutes: 10080, ResetsAt: day.AddDate(0, 0, 3).Add(10 * time.Hour)},
		Secondary: &codex.Limit{UsedPercent: 12, WindowMinutes: 300, ResetsAt: now.Add(2 * time.Hour)},
	}
}

func Data(now time.Time, loc *time.Location) ([]config.Project, map[string]github.RepoData) {
	projects := []config.Project{
		{Name: "Platform", Repos: []string{"demo-org/api", "demo-org/web", failing, "demo-org/infra"}},
		{Name: "Apps", Repos: []string{"demo-org/editor", "demo-org/sync", "demo-org/mobile"}},
	}
	titles := []string{"Handle empty search results", "Cache project settings", "Fix timezone in weekly digest", "Add keyboard shortcuts", "Batch notification delivery", "Refresh staging fixtures", "Simplify retry handling", "Test concurrent updates"}
	authors := []string{"lee", "ari", "sam", "jules"}
	today := metrics.Windows(now, loc).TodayStart
	rng := rand.New(rand.NewSource(today.Unix()))
	data := make(map[string]github.RepoData)
	for i, repo := range (config.Config{Projects: projects}).AllRepos() {
		d := github.RepoData{Repo: repo}
		number := 1200 + i*137
		for day := -8; day <= 0; day++ {
			start := today.AddDate(0, 0, day)
			for j := range 3 + rng.Intn(6) {
				created := start.Add(time.Duration(7*60+rng.Intn(14*60)) * time.Minute)
				end := created.Add(time.Duration(10+rng.Intn(240)) * time.Minute)
				outcome := rng.Intn(12)
				if day == -1 && j == 0 {
					created = today.Add(-time.Duration(2+i) * time.Hour)
					end = today.Add(time.Duration(i*35) * time.Minute)
					outcome = 0
				}
				if day == -2 && j == 0 {
					outcome = 11
				}
				if day == -2 && j == 1 {
					outcome = 10
				}
				number++
				p := github.PR{Repo: repo, Number: number, State: "open", CreatedAt: created, UpdatedAt: created,
					Title: titles[rng.Intn(len(titles))], Author: authors[rng.Intn(len(authors))]}
				if created.After(now) {
					continue
				}
				if outcome == 11 || end.After(now) {
					d.Open = append(d.Open, p)
				} else {
					p.State = "closed"
					p.ClosedAt = &end
					p.UpdatedAt = end
					if outcome != 10 {
						p.MergedAt = &end
					}
					d.RecentlyClosed = append(d.RecentlyClosed, p)
				}
				d.Created = append(d.Created, p)
			}
		}
		data[repo] = d
	}
	return projects, data
}

type Fetcher struct {
	Now      func() time.Time
	Location *time.Location
	fetched  bool
}

func (f *Fetcher) Rate() github.Rate { return github.Rate{Remaining: 4816, Limit: 5000} }

func (f *Fetcher) FetchAll(ctx context.Context, repos []string, _ time.Time, _ int) map[string]github.Result {
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(250 * time.Millisecond):
	}
	_, data := Data(f.Now(), f.Location)
	out := make(map[string]github.Result)
	for _, repo := range repos {
		if f.fetched && repo == failing {
			out[repo] = github.Result{Err: &github.APIError{Repo: repo, Path: "/pulls", Status: 503, Message: "Service unavailable"}}
		} else {
			out[repo] = github.Result{Data: data[repo]}
		}
	}
	f.fetched = true
	return out
}
