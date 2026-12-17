package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/gregmushen/mergetop/internal/codex"
)

const CodexHelp = "Set codex: {} to show local Codex tokens and plan limits."

func CodexSummary(u codex.Usage, now time.Time, loc *time.Location) string {
	return strings.Join(codexParts(u, now.In(loc)), " · ")
}

func codexParts(u codex.Usage, now time.Time) []string {
	var parts []string
	switch {
	case u.Today != nil && sameDay(u.DayStart, now):
		t := u.Today
		parts = append(parts, fmt.Sprintf("Codex tokens today %d (in %d, cached %d, out %d)", t.Total, t.Input, t.Cached, t.Output))
	case !sameDay(u.DayStart, now):
		parts = append(parts, "Codex usage unavailable: waiting for today's refresh")
	default:
		parts = append(parts, "Codex usage unavailable: "+u.TodayProblem)
	}
	if u.Primary != nil {
		parts = append(parts, limitText(u.Primary, now))
	} else if u.Today != nil || !u.LimitAt.IsZero() {
		parts = append(parts, "plan limit unavailable")
	}
	if u.Secondary != nil {
		parts = append(parts, limitText(u.Secondary, now))
	}
	if !u.LimitAt.IsZero() {
		parts = append(parts, age(max(0, now.Sub(u.LimitAt)))+" ago")
	}
	return parts
}

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func limitText(l *codex.Limit, now time.Time) string {
	var window string
	switch minutes := l.WindowMinutes; {
	case minutes == 7*24*60:
		window = "weekly"
	case minutes == 24*60:
		window = "daily"
	case minutes%60 == 0:
		window = fmt.Sprintf("%dh", minutes/60)
	default:
		window = fmt.Sprintf("%dm", minutes)
	}
	reset := l.ResetsAt.In(now.Location())
	format := "01-02 15:04"
	if sameDay(reset, now) {
		format = "15:04"
	}
	return fmt.Sprintf("%s %g%% ↻ %s", window, l.UsedPercent, reset.Format(format))
}

func (m *Model) codexLines() []string {
	if m.codexSource == nil || m.updated.IsZero() {
		return nil
	}
	parts := codexParts(m.codexUsage, m.current)
	var lines []string
	line := parts[0]
	if len(parts) > 1 {
		limits := strings.Join(parts[1:], " · ")
		if next := line + " · " + limits; lipgloss.Width(next) <= m.width {
			line = next
		} else {
			lines = append(lines, muted.Render(clip(line, m.width)))
			line = limits
		}
	}
	return append(lines, muted.Render(clip(line, m.width)))
}
