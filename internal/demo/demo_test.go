package demo

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/metrics"
)

func TestData(t *testing.T) {
	loc := time.FixedZone("PST", -8*3600)
	now := time.Date(2026, 12, 12, 20, 1, 7, 0, loc)
	projects, data := Data(now, loc)
	again, other := Data(now, loc)
	if !reflect.DeepEqual(projects, again) || !reflect.DeepEqual(data, other) {
		t.Fatal("non-deterministic")
	}
	if len(projects) != 2 || projects[0].Name != "Platform" || projects[1].Name != "Apps" || len(projects[0].Repos) != 4 || len(projects[1].Repos) != 3 || len(data) != 7 {
		t.Fatal(projects)
	}
	w := metrics.Windows(now, loc)
	var carry, closed, open bool
	for _, d := range data {
		for _, p := range d.Created {
			if p.CreatedAt.After(now) || p.CreatedAt.Before(metrics.FetchSince(now, loc)) || p.UpdatedAt.After(now) {
				t.Fatal(p)
			}
			if p.Merged() && p.CreatedAt.Before(w.TodayStart) && !p.CreatedAt.Before(w.YesterdayStart) && !p.MergedAt.Before(w.TodayStart) {
				carry = true
			}
			if !p.Merged() && p.State == "closed" {
				closed = true
			}
			if p.State == "open" {
				open = true
			}
		}
	}
	if !carry || !closed || !open {
		t.Fatal(carry, closed, open)
	}
	f := Fetcher{Now: func() time.Time { return now }, Location: loc}
	repos := (config.Config{Projects: projects}).AllRepos()
	for i := range 2 {
		batch := f.FetchAll(t.Context(), repos, metrics.FetchSince(now, loc), 4)
		for _, repo := range repos {
			r := batch[repo]
			if i == 1 && repo == failing {
				var api *github.APIError
				if !errors.As(r.Err, &api) {
					t.Fatal(r.Err)
				}
			} else if r.Err != nil || !reflect.DeepEqual(r.Data, data[repo]) {
				t.Fatal(repo, r.Err)
			}
		}
	}
}
