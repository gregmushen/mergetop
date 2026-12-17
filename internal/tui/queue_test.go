package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
)

type queueTransport struct{ http.Handler }

func (tr queueTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	tr.ServeHTTP(w, r)
	return w.Result(), nil
}

func TestQueueRefresh(t *testing.T) {
	m, f := setup()
	m.cfg.Queue.Gist = "abc123"
	var calls int
	transport := queueTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			fmt.Fprint(w, "[]")
			return
		}
		calls++
		n := calls
		want := ""
		if n > 1 {
			want = `"v1"`
		}
		if r.URL.Path != "/gists/abc123" || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("If-None-Match") != want {
			t.Errorf("request %d: %s, expected ETag %q, got %q", n, r.URL.Path, want, r.Header.Get("If-None-Match"))
		}
		switch n {
		case 1:
			w.Header().Set("ETag", `"v1"`)
			fmt.Fprintf(w, `{"files":{"queue.json":{"content":%q}}}`, `{"version":1,"updated_at":"2026-12-13T03:59:07Z","total":1,"stages":[{"name":"open PR","count":1,"items":[{"id":"T-1","repo":"api","title":"Search"}]}]}`)
		case 2:
			w.WriteHeader(503)
		default:
			w.WriteHeader(304)
		}
	})}
	m.source = func() (Fetcher, error) {
		c := github.NewClient("test")
		c.HTTP.Transport = transport
		return c, nil
	}
	refresh(m)
	contains(t, m, "Queue 1 · open PR 1 · updated 2m ago", "T-1")
	refresh(m)
	contains(t, m, "queue unavailable: HTTP 503", "PRs opened today")
	for _, s := range []string{"Queue 0", "Queue 1", "abc123", "T-1"} {
		if strings.Contains(m.View(), s) {
			t.Fatal(m.View())
		}
	}
	f.now = f.now.Add(m.cfg.RefreshInterval)
	_, cmd := m.Update(tick{})
	m.Update(cmd().(tea.BatchMsg)[1]())
	contains(t, m, "Queue 1 · open PR 1 · updated 7m ago", "T-1")
}

func TestQueueDashboard(t *testing.T) {
	cfg, err := config.Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, f := setup()
	m := New(cfg, func() time.Time { return f.now }, nil, nil)
	cfg.Queue.File = "../../examples/queue.example.json"
	m.cfg = cfg
	q, err := github.ReadQueueFile(cfg.Queue.File)
	if err != nil {
		t.Fatal(err)
	}
	q.UpdatedAt = m.now().Add(-2 * time.Minute)
	for i := 0; i < 5; i++ {
		q.Stages[1].Items = append(q.Stages[1].Items, github.QueueItem{ID: fmt.Sprint("Q-", 44+i), Repo: "widgets", Title: "Add docs"})
		q.Stages[1].Count++
		q.Total++
	}
	q.Stages[0].Items[0].Title = strings.Repeat("界", 100) + "\n"
	b := Batch{Queue: q, Results: map[string]github.Result{}}
	for _, repo := range cfg.AllRepos() {
		b.Results[repo] = github.Result{}
	}
	m.Update(tea.WindowSizeMsg{Width: 102, Height: 16})
	m.Update(b)
	check := func() {
		t.Helper()
		if lipgloss.Height(m.View()) != 16 || lipgloss.Width(m.View()) > 102 {
			t.Fatal(m.View())
		}
	}
	check()
	t.Log("\n" + m.View())
	contains(t, m, "Queue 7 · Review PR 1 · Queued 6 · updated 2m ago", "Q-42", "…", "MERGED-TODAY", "desktop", "q queue")
	visible := strings.Count(m.View(), "Q-4")
	if visible < 1 || visible >= 7 {
		t.Fatal(m.View())
	}
	contains(t, m, fmt.Sprintf("+%d more", 7-visible))
	m.Update(key("q"))
	check()
	contains(t, m, "Q-48", "q back")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 6})
	for range 10 {
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	contains(t, m, "Q-48")
	m.Update(tea.WindowSizeMsg{Width: 102, Height: 16})
	m.Update(key("q"))
	contains(t, m, "PRs opened today", "q queue")
}

func TestQueueDisabled(t *testing.T) {
	m, _ := setup()
	refresh(m)
	m.Update(key("q"))
	if view := m.View(); m.fullQueue || strings.Contains(strings.ToLower(view), "queue") {
		t.Fatal(view)
	}
}

func TestQueueSanitizesDisplayText(t *testing.T) {
	q := github.Queue{Total: 1, Stages: []github.QueueStage{
		{Name: "Review\x1b PR", Count: 1, Items: []github.QueueItem{
			{ID: "Q-1\n", Repo: "widgets\t", Title: "Fix\x00" + strings.Repeat("界", 100)},
		}},
	}}
	summary := QueueSummary(q, nil, time.Time{})
	rows := QueueItems(q)
	if !strings.Contains(summary, "Review  PR 1") || len(rows) != 1 ||
		strings.ContainsAny(summary+rows[0], "\x1b\n\t\x00") || !strings.HasSuffix(rows[0], "…") {
		t.Fatal(summary, rows)
	}
}
