package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/demo"
	"github.com/gregmushen/mergetop/internal/github"
)

type stub struct {
	now       time.Time
	fail      map[string]error
	calls     int
	alternate bool
}

func (f *stub) Rate() github.Rate { return github.Rate{Remaining: 44, Limit: 60} }
func (f *stub) FetchAll(_ context.Context, repos []string, _ time.Time, _ int) map[string]github.Result {
	f.calls++
	out := make(map[string]github.Result)
	for _, repo := range repos {
		err := f.fail[repo]
		if f.alternate && f.calls%2 == 0 {
			err = errors.New("offline")
		}
		if err != nil {
			out[repo] = github.Result{Err: err}
			continue
		}
		p := github.PR{Number: f.calls, CreatedAt: f.now.Truncate(time.Hour), State: "open"}
		out[repo] = github.Result{Data: github.RepoData{Repo: repo, Created: []github.PR{p}, Open: []github.PR{p}}}
	}
	return out
}
func setup() (*Model, *stub) {
	loc := time.FixedZone("PST", -8*3600)
	f := &stub{now: time.Date(2026, 12, 12, 20, 1, 7, 0, loc).UTC(), fail: map[string]error{}}
	cfg := config.Config{Location: loc, RefreshInterval: 5 * time.Minute, StaleAfter: 15 * time.Minute, Projects: []config.Project{
		{Name: "one", Repos: []string{"x/a"}}, {Name: "two", Repos: []string{"x/a", "x/b"}},
	}}
	return New(cfg, func() time.Time { return f.now }, func() (Fetcher, error) { return f, nil }, nil), f
}
func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
func refresh(m *Model)        { _, cmd := m.Update(key("r")); m.Update(cmd()) }
func contains(t *testing.T, m *Model, want ...string) {
	t.Helper()
	view := m.View()
	for _, s := range want {
		if !strings.Contains(view, s) {
			t.Fatalf("missing %q in\n%s", s, view)
		}
	}
}

func TestHelpOverlay(t *testing.T) {
	m, _ := setup()
	m.cfg.Queue.File = "../../examples/queue.example.json"
	refresh(m)
	contains(t, m, "? help")
	m.Update(key("q"))
	contains(t, m, "q back")
	queue := m.View()

	m.Update(key("?"))
	contains(t, m, "Dashboard keys", KeyHelp, CodexHelp)
	m.Update(key("q"))
	_, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quit == nil || quit() != tea.Quit() {
		t.Fatal("Ctrl+C did not quit while help was open")
	}
	m.Update(key("?"))
	if m.View() != queue {
		t.Fatal("closing help did not restore the queue view")
	}
}
func TestRefresh(t *testing.T) {
	m, f := setup()
	contains(t, m, "loading…", "—")
	init := m.Init()().(tea.BatchMsg)
	m.Update(init[1]())
	contains(t, m, "Updated 20:01:07 PST", "05:00", "API 44/60", "PRs opened today")
	f.now = f.now.Add(time.Second)
	m.Update(tick{})
	contains(t, m, "04:59")
	_, cmd := m.Update(key("r"))
	if cmd == nil || !m.busy {
		t.Fatal("refresh did not start")
	}
	if _, again := m.Update(key("r")); again != nil {
		t.Fatal("overlap")
	}
	m.Update(cmd())
	if f.calls != 2 || m.busy {
		t.Fatal(f.calls)
	}
}

func TestFailures(t *testing.T) {
	m, f := setup()
	refresh(m)
	f.fail["x/b"] = errors.New("offline")
	refresh(m)
	if m.snapshot.OpenedToday != 2 || m.repos["x/b"].data.Created[0].Number != 1 {
		t.Fatal(m.snapshot)
	}
	contains(t, m, "✗ x/b: offline")
	f.now = f.now.Add(16 * time.Minute)
	refresh(m)
	contains(t, m, "⚠ stale: x/b last ok 20:01", "✗ x/b")
	m, f = setup()
	f.fail["x/b"] = errors.New("offline")
	refresh(m)
	contains(t, m, "partial: 1 of 2 repos")
	m, f = setup()
	f.fail["x/a"] = errors.New("offline")
	f.fail["x/b"] = errors.New("offline")
	refresh(m)
	contains(t, m, "—", "✗ x/a: offline +1 more")
	if strings.Contains(m.View(), "█") || strings.Contains(m.View(), "merged 0") {
		t.Fatal(m.View())
	}
}

func TestRate(t *testing.T) {
	m, f := setup()
	reset := f.now.Add(time.Hour)
	f.fail["x/a"] = &github.RateLimitError{ResetAt: reset}
	refresh(m)
	if !m.next.Equal(reset.Add(5 * time.Second)) {
		t.Fatal(m.next)
	}
	contains(t, m, "rate limited until 21:01:07")
	f.now = reset
	m.Update(tick{})
	if m.busy {
		t.Fatal("early fetch")
	}
	f.now = f.now.Add(5 * time.Second)
	m.Update(tick{})
	if !m.busy {
		t.Fatal("missed reset")
	}
}

func TestMidnight(t *testing.T) {
	m, f := setup()
	f.now = time.Date(2026, 12, 12, 23, 59, 59, 0, m.cfg.Location).UTC()
	refresh(m)
	if m.snapshot.OpenedToday != 2 {
		t.Fatal(m.snapshot)
	}
	f.now = f.now.Add(2 * time.Second)
	_, cmd := m.Update(tick{})
	if !m.busy || cmd == nil || m.snapshot.OpenedToday != 0 || m.snapshot.Yesterday != 2 {
		t.Fatal(m.snapshot)
	}
}

func TestViews(t *testing.T) {
	m, _ := setup()
	refresh(m)
	for _, tc := range []struct {
		k    tea.KeyMsg
		name string
		n    int
	}{
		{key("a"), "All", 2}, {key("1"), "one", 1}, {key("2"), "two", 2}, {key("0"), "All", 2}, {tea.KeyMsg{Type: tea.KeyTab}, "one", 1},
	} {
		m.Update(tc.k)
		contains(t, m, "["+tc.name+"]")
		if m.snapshot.OpenedToday != tc.n || len(m.snapshot.PerRepo) != tc.n {
			t.Fatal(m.snapshot)
		}
	}
}

func TestResize(t *testing.T) {
	m, f := setup()
	projects, data := demo.Data(f.now, m.cfg.Location)
	cfg := m.cfg
	cfg.Projects = projects
	m = New(cfg, m.now, m.source, nil)
	b := Batch{Results: map[string]github.Result{}, Rate: f.Rate()}
	for repo, d := range data {
		for i := range d.RecentlyClosed {
			d.RecentlyClosed[i].Title = strings.Repeat("✨界", 100) + "\nline"
		}
		d.Created = nil
		b.Results[repo] = github.Result{Data: d}
	}
	m.Update(b)
	for _, size := range [][2]int{{60, 16}, {80, 24}, {100, 28}, {120, 40}, {250, 70}} {
		w, h := size[0], size[1]
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		view := m.View()
		lines := strings.Split(view, "\n")
		if len(lines) > h {
			t.Fatal(size, len(lines))
		}
		for _, line := range lines {
			if lipgloss.Width(line) > w {
				t.Fatalf("%v %q", size, line)
			}
		}
		if w == 100 {
			contains(t, m, "Recently merged", " ago)", "MERGED-TODAY")
			t.Log("\n" + view)
		}
	}
}

func TestUnattended(t *testing.T) {
	m, f := setup()
	f.alternate = true
	refresh(m)
	for range 3 * 86400 {
		f.now = f.now.Add(time.Second)
		_, cmd := m.Update(tick{})
		if m.busy {
			m.Update(cmd().(tea.BatchMsg)[1]())
		}
		if len(m.repos) != 2 || len(m.snapshot.PerRepo) != 2 {
			t.Fatal("repo count changed")
		}
		for _, r := range m.repos {
			if len(r.data.Created) != 1 || len(r.data.Open) != 1 || r.data.Created[0].Number != f.calls-(f.calls+1)%2 {
				t.Fatal(r)
			}
		}
	}
	if f.calls < 864 {
		t.Fatal(f.calls)
	}
	contains(t, m, "PRs opened today", "API 44/60")
}

func TestAuthRecovery(t *testing.T) {
	m, f := setup()
	source := m.source
	m.source = func() (Fetcher, error) {
		return nil, errors.New(`GitHub auth: could not read the CLI login. Run gh auth login --hostname github.com`)
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	refresh(m)
	contains(t, m, "—", "GitHub auth:", "Run gh auth login --hostname github.com")
	if f.calls != 0 {
		t.Fatal("fetch attempted without a credential")
	}
	m.source = source
	refresh(m)
	if strings.Contains(m.View(), "GitHub auth:") || m.snapshot.OpenedToday != 2 {
		t.Fatal(m.View())
	}
}
