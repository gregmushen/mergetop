package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gregmushen/mergetop/internal/codex"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/tui"
)

type results map[string]github.Result

func (r results) Rate() github.Rate { return github.Rate{} }
func (r results) FetchAll(context.Context, []string, time.Time, int) map[string]github.Result {
	return r
}

func TestReport(t *testing.T) {
	loc := time.FixedZone("PST", -8*3600)
	now := time.Date(2026, 12, 12, 20, 1, 7, 0, loc).UTC()
	cfg := config.Config{Location: loc, Projects: []config.Project{{Name: "Platform", Repos: []string{"org/b", "org/a"}}, {Name: "Apps", Repos: []string{"org/a"}}}}
	open := github.PR{Number: 11, State: "open", CreatedAt: now, UpdatedAt: now, Author: "alex"}
	merged := github.PR{Number: 2, State: "closed", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now, MergedAt: &now, Author: "sam"}
	older := github.PR{Number: 1, State: "closed", CreatedAt: now.Add(-24 * time.Hour), UpdatedAt: now, MergedAt: &now}
	old := merged
	old.State = "open"
	old.MergedAt = nil
	old.UpdatedAt = old.CreatedAt
	batch := results{
		"org/a": {Data: github.RepoData{Created: []github.PR{open, old}, Open: []github.PR{open}, RecentlyClosed: []github.PR{older, merged}}},
		"org/b": {Data: github.RepoData{Created: []github.PR{{Number: 1, State: "closed", CreatedAt: now, Author: "lou"}}}},
	}
	source := func() (tui.Fetcher, error) { return batch, nil }
	var out strings.Builder
	code := report(&out, cfg, source, nil, now, true)
	const want = `mergetop once · 2026-12-12 20:01:07 PST · window today = 2026-12-12 00:00 PST .. 2026-12-13 00:00 PST
[All]       opened today 3 (merged 1, open 1, closed 1) · merged today 2 · last hour 2 · yesterday 1 · open now 1
[Platform]  opened today 3 (merged 1, open 1, closed 1) · merged today 2 · last hour 2 · yesterday 1 · open now 1
[Apps]      opened today 2 (merged 1, open 1, closed 0) · merged today 2 · last hour 1 · yesterday 1 · open now 1
per repo (All): org/a opened 2 merged-cohort 1 merged-today 2 open-now 1
per repo (All): org/b opened 1 merged-cohort 0 merged-today 0 open-now 0
opened  org/a#2  merged  18:01  sam
opened  org/a#11  open  20:01  alex
opened  org/b#1  closed  20:01  lou
merged  org/a#1  20:01  created 2026-12-11
merged  org/a#2  20:01  created 2026-12-12
errors: none
`
	if code != 0 || out.String() != want {
		t.Fatal(code, out.String())
	}
	batch["org/b"] = github.Result{Err: errors.New("offline")}
	out.Reset()
	if report(&out, cfg, source, nil, now, false) != 1 || !strings.HasSuffix(out.String(), "errors: org/b: offline\n") || strings.Contains(out.String(), "#") {
		t.Fatal(out.String())
	}
}

func TestCredentialRefresh(t *testing.T) {
	calls := 0
	source := live(func() (string, error) {
		calls++
		if calls == 1 {
			return "private output", errors.New("exit status 1")
		}
		return "fresh", nil
	})
	_, err := source()
	if err == nil || !strings.Contains(err.Error(), "gh auth login --hostname github.com") || strings.Contains(err.Error(), "private output") || strings.Contains(err.Error(), "exit status 1") {
		t.Fatal(err)
	}
	first, err := source()
	if err != nil || first == nil {
		t.Fatal("auth did not recover")
	}
	second, err := source()
	if err != nil || first == second || calls != 3 {
		t.Fatal("expected new client and credential each refresh")
	}
}

func TestReportQueueFile(t *testing.T) {
	now := time.Date(2026, 1, 15, 18, 0, 0, 0, time.UTC)
	cfg := config.Config{
		Location: time.UTC,
		Queue:    config.QueueSource{File: "../../examples/queue.example.json"},
		Projects: []config.Project{{Name: "Platform", Repos: []string{"example-org/widgets"}}},
	}
	source := func() (tui.Fetcher, error) { return results{"example-org/widgets": {}}, nil }
	var out strings.Builder
	if status := report(&out, cfg, source, nil, now, false); status != 0 ||
		!strings.Contains(out.String(), "Queue 2 · Review PR 1 · Queued 1 · updated 0m ago") ||
		!strings.Contains(out.String(), "Q-42") {
		t.Fatal(status, out.String())
	}
	cfg.Queue.File = "missing-queue.json"
	out.Reset()
	if status := report(&out, cfg, source, nil, now, false); status != 0 ||
		!strings.Contains(out.String(), "opened today 0") ||
		!strings.Contains(out.String(), "queue unavailable: queue file does not exist") {
		t.Fatal(status, out.String())
	}
}

func TestReportCodexGolden(t *testing.T) {
	loc := time.FixedZone("PST", -8*3600)
	now := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	cfg := config.Config{
		Location: loc,
		Projects: []config.Project{{Name: "Example", Repos: []string{"example-org/widgets"}}},
	}
	source := func() (tui.Fetcher, error) { return results{"example-org/widgets": {}}, nil }
	usage := func(now time.Time, loc *time.Location) codex.Usage {
		return codex.Read("../../internal/codex/testdata/sessions", now, loc)
	}
	want, err := os.ReadFile("testdata/once-codex.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if status := report(&out, cfg, source, usage, now, false); status != 0 || out.String() != string(want) {
		t.Fatalf("status %d\ngot:\n%s\nwant:\n%s", status, out.String(), want)
	}
}
