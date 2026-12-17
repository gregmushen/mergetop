package tui

import (
	"os"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/demo"
)

func TestDemoSnapshot(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.Ascii)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	now := func() time.Time { return time.Date(2026, 12, 16, 18, 30, 0, 0, time.UTC) }
	cfg := config.Config{Location: time.UTC, RefreshInterval: 30 * time.Second, StaleAfter: 90 * time.Second}
	cfg.Projects, _ = demo.Data(now(), cfg.Location)
	source := func() (Fetcher, error) {
		return &demo.Fetcher{Now: now, Location: cfg.Location}, nil
	}
	m := New(cfg, now, source, demo.CodexUsage)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	refresh(m)
	want, err := os.ReadFile("testdata/demo.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.View() + "\n"; got != string(want) {
		t.Fatalf("demo view changed:\n%s", got)
	}
}
