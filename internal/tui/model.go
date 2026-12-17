package tui

import (
	"context"
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gregmushen/mergetop/internal/codex"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/metrics"
)

type Fetcher interface {
	FetchAll(context.Context, []string, time.Time, int) map[string]github.Result
	Rate() github.Rate
}

// Source creates a fresh authenticated client for each refresh.
type Source func() (Fetcher, error)

type Batch struct {
	Codex    codex.Usage
	Queue    github.Queue
	QueueErr error
	Results  map[string]github.Result
	Rate     github.Rate
	Err      error
}

func Fetch(ctx context.Context, cfg config.Config, source Source, usage codex.Source, now time.Time, cached github.Queue) Batch {
	f, err := source()
	b := Batch{Err: err}
	if err == nil {
		repos := cfg.AllRepos()
		b.Results = f.FetchAll(ctx, repos, metrics.FetchSince(now, cfg.Location), 4)
		if b.Results == nil {
			b.Results = make(map[string]github.Result)
		}
		for _, repo := range repos {
			if _, ok := b.Results[repo]; !ok {
				b.Results[repo] = github.Result{Err: errors.New("missing fetch result")}
			}
		}
	}
	switch {
	case cfg.Queue.Gist != "":
		if g, ok := f.(interface {
			FetchQueueGist(context.Context, string, github.Queue) (github.Queue, error)
		}); ok && err == nil {
			b.Queue, b.QueueErr = g.FetchQueueGist(ctx, cfg.Queue.Gist, cached)
		} else {
			b.QueueErr = errors.New("GitHub authentication unavailable")
		}
	case cfg.Queue.File != "":
		b.Queue, b.QueueErr = github.ReadQueueFile(cfg.Queue.File)
	case cfg.Queue.URL != "":
		b.Queue, b.QueueErr = github.FetchQueueURL(ctx, cfg.Queue.URL)
	}
	if err == nil {
		b.Rate = f.Rate()
	}
	if usage != nil {
		b.Codex = usage(now, cfg.Location)
	}
	return b
}

type repoState struct {
	data github.RepoData
	okAt time.Time
	err  error
}

type Model struct {
	codexSource                   codex.Source
	codexUsage                    codex.Usage
	queue                         github.Queue
	queueErr                      error
	fullQueue                     bool
	queueOffset                   int
	showHelp                      bool
	cfg                           config.Config
	now                           func() time.Time
	source                        Source
	views                         []config.Project
	selected, width, height       int
	repos                         map[string]repoState
	snapshot                      metrics.Snapshot
	current, updated, next, reset time.Time
	busy, rollover                bool
	rate                          github.Rate
	auth                          error
}

func New(cfg config.Config, now func() time.Time, source Source, usage codex.Source) *Model {
	m := &Model{cfg: cfg, now: now, source: source, codexSource: usage, width: 100, height: 28, repos: make(map[string]repoState)}
	m.views = append([]config.Project{{Name: "All", Repos: cfg.AllRepos()}}, cfg.Projects...)
	m.current = now().In(cfg.Location)
	return m
}

type tick struct{}

func timer() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tick{} }) }

func (m *Model) Init() tea.Cmd { return tea.Batch(timer(), m.start()) }

func (m *Model) start() tea.Cmd {
	if m.busy || (!m.reset.IsZero() && m.current.Before(m.reset.Add(5*time.Second))) {
		return nil
	}
	m.busy = true
	m.rollover = false
	cfg, source, usage, now, cached := m.cfg, m.source, m.codexSource, m.current, m.queue
	return func() tea.Msg { return Fetch(context.Background(), cfg, source, usage, now, cached) }
}

func (m *Model) finish(b Batch) {
	m.busy = false
	m.updated = m.current
	m.next = m.current.Add(m.cfg.RefreshInterval)
	m.reset = time.Time{}
	m.auth = b.Err
	m.codexUsage = b.Codex
	m.queueErr = b.QueueErr
	if b.QueueErr == nil {
		m.queue = b.Queue
	}
	if b.Err == nil {
		m.rate = b.Rate
	}
	for _, repo := range m.views[0].Repos {
		state := m.repos[repo]
		r := b.Results[repo]
		state.err = r.Err
		if b.Err != nil {
			state.err = b.Err
		}
		if state.err == nil {
			state.data = r.Data
			state.data.Repo = repo
			state.okAt = m.current
		} else {
			var limit *github.RateLimitError
			if errors.As(state.err, &limit) && limit.ResetAt.After(m.reset) {
				m.reset = limit.ResetAt.In(m.cfg.Location)
			}
		}
		m.repos[repo] = state
	}
	if until := m.reset.Add(5 * time.Second); until.After(m.next) {
		m.next = until
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	now := m.now().In(m.cfg.Location)
	if now.Year() != m.current.Year() || now.YearDay() != m.current.YearDay() {
		m.rollover = true
	}
	m.current = now
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		k := msg.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		if k == "?" {
			m.showHelp = !m.showHelp
			return m, nil
		}
		if m.showHelp {
			return m, nil
		}
		switch k {
		case "q":
			if m.cfg.Queue.Enabled() {
				m.fullQueue = !m.fullQueue
				m.queueOffset = 0
			}
		case "down", "j":
			if m.fullQueue {
				m.queueOffset++
			}
		case "up", "k":
			if m.fullQueue {
				m.queueOffset--
			}
		case "a", "0":
			m.selected = 0
		case "tab":
			m.selected = (m.selected + 1) % len(m.views)
		case "r":
			cmd = m.start()
		default:
			if len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'0') < len(m.views) {
				m.selected = int(k[0] - '0')
			}
		}
	case tick:
		cmd = timer()
		if !now.Before(m.next) || m.rollover {
			cmd = tea.Batch(cmd, m.start())
		}
	case Batch:
		m.finish(msg)
		if m.rollover {
			cmd = m.start()
		}
	}
	m.queueOffset = min(max(0, m.queueOffset), m.maxQueueOffset())
	var data []github.RepoData
	for _, repo := range m.views[m.selected].Repos {
		if state := m.repos[repo]; !state.okAt.IsZero() {
			data = append(data, state.data)
		}
	}
	m.snapshot = metrics.ComputeRecent(data, now, m.cfg.Location, m.height)
	return m, cmd
}
