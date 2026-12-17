package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func loadText(t *testing.T, s string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

const projects = "projects:\n  z: {repositories: [o/z, o/a]}\n  a: {repositories: [o/a, o/b]}\n"

func TestLoad(t *testing.T) {
	c, err := loadText(t, projects)
	if err != nil {
		t.Fatal(err)
	}
	if c.Location != time.Local || c.RefreshInterval != 5*time.Minute || c.StaleAfter != 15*time.Minute || c.Projects[0].Name != "z" || !slices.Equal(c.AllRepos(), []string{"o/z", "o/a", "o/b"}) {
		t.Fatal(c)
	}
	c, err = loadText(t, "timezone: UTC\nrefresh_interval: 30s\n"+projects)
	if err != nil || c.Location != time.UTC || c.StaleAfter != 90*time.Second {
		t.Fatal(c, err)
	}
	c, err = loadText(t, "stale_after: 1h\n"+projects)
	if err != nil || c.StaleAfter != time.Hour {
		t.Fatal(c, err)
	}
	c, err = Load("../../config.example.yaml")
	if err != nil || len(c.AllRepos()) != 3 {
		t.Fatal(c, err)
	}
}

func TestInvalid(t *testing.T) {
	for input, want := range map[string]string{
		"junk: true\n" + projects:                   "junk",
		"projects: {z: {repos: [o/z]}}":             "repos",
		"timezone: unknown/tz\n" + projects:         "unknown/tz",
		"refresh_interval: 29s\n" + projects:        "29s",
		"refresh_interval: bad\n" + projects:        "bad",
		"stale_after: bad\n" + projects:             "stale_after",
		"projects: {}":                              "projects",
		"projects: {empty: {}}":                     "empty",
		"projects: {z: {repositories: [o/z, o/z]}}": "duplicate",
		"projects: {z: {repositories: [o/z/x]}}":    "o/z/x",
		"projects: {z: {repositories: [missing]}}":  "missing",
	} {
		if _, err := loadText(t, input); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s, got %v", input, want, err)
		}
	}
}

func TestQueueSource(t *testing.T) {
	for input, want := range map[string]QueueSource{
		"":                        {},
		"queue: {gist: abc123}\n": {Gist: "abc123"},
		"queue: {url: https://example.org/queue.json}\n": {URL: "https://example.org/queue.json"},
	} {
		c, err := loadText(t, input+projects)
		if err != nil || c.Queue != want {
			t.Fatalf("%q: got %v, %v", input, c.Queue, err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("queue: {file: snapshots/queue.json}\n"+projects), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Queue.File != filepath.Join(dir, "snapshots", "queue.json") {
		t.Fatal(cfg.Queue, err)
	}
	for _, input := range []string{
		"queue:", "queue: null", "queue: []", "queue: {}",
		"queue: {file: ''}", "queue: {gist: '  '}", "queue: {gist: null}",
		"queue: {gist: 12}", "queue: {file: ./queue.json, gist: abc123}",
		"queue: {file: a, file: b}", "queue: {other: x}",
		"queue: {url: http://example.org/private-path}",
		"queue: {url: https://name@host.test/private-path}",
	} {
		if _, err := loadText(t, input+"\n"+projects); err == nil || strings.Contains(err.Error(), "private-path") {
			t.Errorf("expected a safe validation error for %q, got %v", input, err)
		}
	}
}

func TestCodexSource(t *testing.T) {
	cfg, err := loadText(t, projects)
	if err != nil || cfg.Codex != nil {
		t.Fatal(cfg.Codex, err)
	}
	cfg, err = loadText(t, "codex: {}\n"+projects)
	if err != nil || cfg.Codex == nil || cfg.Codex.SessionsDir != "" {
		t.Fatal(cfg.Codex, err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("codex: {sessions_dir: logs/sessions}\n"+projects), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.Codex == nil || cfg.Codex.SessionsDir != filepath.Join(dir, "logs", "sessions") {
		t.Fatal(cfg.Codex, err)
	}
	for _, input := range []string{
		"codex: null", "codex: []", "codex: {sessions_dir: 123}",
		"codex: {sessions_dir: ''}", "codex: {other: logs}",
	} {
		if _, err := loadText(t, input+"\n"+projects); err == nil || !strings.Contains(err.Error(), "codex") {
			t.Errorf("%s: expected a Codex config error, got %v", input, err)
		}
	}
}

func TestRepoCasing(t *testing.T) {
	c, err := loadText(t, "projects: {first: {repositories: [Org/Repo]}, second: {repositories: [org/repo]}}")
	if err != nil || !slices.Equal(c.AllRepos(), []string{"Org/Repo"}) || !slices.Equal(c.Projects[1].Repos, []string{"Org/Repo"}) {
		t.Fatal(c, err)
	}
	if _, err := loadText(t, "projects: {p: {repositories: [Org/Repo, org/repo]}}"); err == nil {
		t.Fatal("duplicate repository accepted")
	}
}
