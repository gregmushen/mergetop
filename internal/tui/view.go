package tui

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/metrics"
)

var (
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	muted  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	bad    = lipgloss.NewStyle().Foreground(lipgloss.Color("167"))
)

const KeyHelp = `  ?                 Open or close help.
  0 or a            Show all projects.
  1–9               Select a project.
  Tab               Cycle through projects.
  r                 Refresh.
  q                 Toggle the full queue when configured.
  Up/Down or k/j    Scroll the full queue.
  Ctrl+C            Quit.`

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ' '
		}
		return r
	}, s)
}

func clip(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = clean(s)
	if lipgloss.Width(s) <= w {
		return s
	}
	n := 0
	for i, r := range s {
		n += lipgloss.Width(string(r))
		if n >= w {
			return s[:i] + "…"
		}
	}
	return "…"
}

func align(left, right string, w int) string {
	room := w - lipgloss.Width(right)
	if room <= 1 {
		return clip(right, w)
	}
	left = clip(left, room-1)
	return left + strings.Repeat(" ", room-lipgloss.Width(left)) + right
}

func (m *Model) header() string {
	names := make([]string, len(m.views))
	for i, p := range m.views {
		names[i] = clean(p.Name)
	}
	selected := "[" + names[m.selected] + "]"
	names[m.selected] = selected
	left := "PR throughput · " + strings.Join(names, " ")
	right := "loading…"
	if !m.updated.IsZero() {
		secs := int((max(0, m.next.Sub(m.current)) + time.Second - 1) / time.Second)
		right = fmt.Sprintf("Updated %s · next refresh %02d:%02d", m.updated.Format("15:04:05 MST"), secs/60, secs%60)
		if m.busy {
			right = "Updated " + m.updated.Format("15:04:05 MST") + " · refreshing…"
		}
	}
	if lipgloss.Width(left+" "+right) > m.width {
		left = strings.Join(names, " ")
	}
	if lipgloss.Width(left+" "+right) > m.width {
		left = selected
	}
	line := align(left, right, m.width)
	return strings.Replace(line, selected, accent.Render(selected), 1)
}

var digits = [10][5]string{
	{"███", "█ █", "█ █", "█ █", "███"},
	{" █ ", "██ ", " █ ", " █ ", "███"},
	{"███", "  █", "███", "█  ", "███"},
	{"███", "  █", "███", "  █", "███"},
	{"█ █", "█ █", "███", "  █", "  █"},
	{"███", "█  ", "███", "  █", "███"},
	{"███", "█  ", "███", "█ █", "███"},
	{"███", "  █", "  █", "  █", "  █"},
	{"███", "█ █", "███", "█ █", "███"},
	{"███", "█ █", "███", "  █", "███"},
}

func rate(r *float64) string {
	if r == nil {
		return "–"
	}
	return fmt.Sprintf("%.0f%%", 100*(*r))
}

func (m *Model) hero() []string {
	s := m.snapshot
	n := strconv.Itoa(s.OpenedToday)
	lines := make([]string, 5)
	for i := range lines {
		for _, d := range n {
			lines[i] += digits[d-'0'][i] + " "
		}
	}
	lines[2] += "  PRs opened today"
	if total := len(m.views[m.selected].Repos); len(s.PerRepo) < total {
		lines[3] += fmt.Sprintf("  partial: %d of %d repos", len(s.PerRepo), total)
	}
	for i, line := range lines {
		lines[i] = accent.Render(clip(line, m.width))
	}
	lines = append(lines, fmt.Sprintf("merged %d · open %d · closed %d   merge rate %s", s.CohortMerged, s.CohortOpen, s.CohortClosedUnmerged, rate(s.MergeRate)))
	parts := []string{fmt.Sprintf("merged today (any age) %d", s.MergedToday), fmt.Sprintf("last hour %d", s.LastHour), fmt.Sprintf("yesterday %d", s.Yesterday), fmt.Sprintf("this week %d", s.ThisWeek), fmt.Sprintf("7-day avg %.1f/day", s.Avg7d)}
	line := ""
	for _, p := range parts {
		if line != "" {
			if lipgloss.Width(line+" · "+p) > m.width {
				lines = append(lines, line)
				line = ""
			} else {
				line += " · "
			}
		}
		line += p
	}
	median := "–"
	if d := s.MedianTimeToMerge; d != nil {
		median = fmt.Sprintf("%dh %02dm", *d/time.Hour, *d/time.Minute%60)
	}
	lines = append(lines, line, fmt.Sprintf("median time to merge (7d) %s · open now %d", median, s.CurrentOpen))
	for i := 5; i < len(lines); i++ {
		lines[i] = clip(lines[i], m.width)
	}
	return lines
}

func spark(s metrics.Snapshot, hour int) string {
	levels := []rune("▁▂▃▄▅▆▇█")
	peak := slices.Max(s.Hourly[:hour+1])
	var b strings.Builder
	for h, v := range s.Hourly {
		switch {
		case h > hour:
			b.WriteByte(' ')
		case v == 0:
			b.WriteRune('·')
		default:
			b.WriteRune(levels[(v*8-1)/peak])
		}
	}
	return b.String()
}

func table(stats []metrics.RepoStats, names map[string]string, width int) []string {
	rows := [][]string{{"REPO", "TODAY", "MERGED", "RATE", "1H", "YDAY", "OPEN", "MERGED-TODAY"}}
	num := strconv.Itoa
	for _, r := range stats {
		rows = append(rows, []string{names[r.Repo], num(r.OpenedToday), num(r.CohortMerged), rate(r.MergeRate), num(r.LastHour), num(r.Yesterday), num(r.Open), num(r.MergedToday)})
	}
	sizes := make([]int, len(rows[0]))
	for _, row := range rows {
		for j, v := range row {
			sizes[j] = max(sizes[j], lipgloss.Width(v))
		}
	}
	sizes[0] = min(sizes[0], width/3)
	used := sizes[0]
	cols := 1
	for cols < len(sizes) && used+2+sizes[cols] <= width {
		used += 2 + sizes[cols]
		cols++
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		name := clip(row[0], sizes[0])
		line := name + strings.Repeat(" ", sizes[0]-lipgloss.Width(name))
		for j := 1; j < cols; j++ {
			line += "  " + strings.Repeat(" ", sizes[j]-lipgloss.Width(row[j])) + row[j]
		}
		lines[i] = line
	}
	lines[0] = muted.Render(lines[0])
	return lines
}

func age(d time.Duration) string {
	if d >= 24*time.Hour {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	if d >= time.Hour {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

func RepoError(repo string, err error) string {
	return repo + ": " + strings.TrimPrefix(clean(err.Error()), repo+": ")
}

func (m *Model) warnings() []string {
	var lines []string
	var first, stale string
	failures := 0
	for _, repo := range m.views[m.selected].Repos {
		state := m.repos[repo]
		if stale == "" && !state.okAt.IsZero() && m.current.Sub(state.okAt) > m.cfg.StaleAfter {
			stale = "⚠ stale: " + repo + " last ok " + state.okAt.Format("15:04")
		}
		if state.err != nil {
			failures++
			if first == "" {
				first = "✗ " + RepoError(repo, state.err)
				var limit *github.RateLimitError
				var auth *github.AuthError
				if errors.As(state.err, &limit) {
					first = "✗ " + repo + ": rate limited"
				}
				if errors.As(state.err, &auth) {
					first = "✗ " + repo + ": GitHub auth: HTTP 401. Run gh auth login --hostname github.com"
				}
			}
		}
	}
	if m.auth != nil {
		message := clean(m.auth.Error())
		if lipgloss.Width(message)+3 > m.width {
			if why, action, ok := strings.Cut(message, ". Run "); ok {
				lines = append(lines, why+".")
				message = "Run " + action
			}
		}
		lines = append(lines, message)
	} else if failures > 0 {
		suffix := ""
		if failures > 1 {
			suffix = fmt.Sprintf(" +%d more", failures-1)
		}
		room := m.width - lipgloss.Width(suffix)
		if len(m.snapshot.PerRepo) == 0 {
			room -= 3
		}
		lines = append(lines, clip(first, room)+suffix)
	}
	if !m.reset.IsZero() {
		lines = append(lines, "rate limited until "+m.reset.Format("15:04:05"))
	}
	if stale != "" {
		lines = append(lines, stale)
	}
	return lines
}

func (m *Model) View() string {
	w, h := m.width, m.height
	if w < 1 || h < 1 {
		return ""
	}
	if m.showHelp {
		lines := strings.Split("Dashboard keys\n"+KeyHelp+"\n\n"+CodexHelp, "\n")
		lines = lines[:min(h, len(lines))]
		for i, line := range lines {
			lines[i] = clip(line, w)
		}
		return strings.Join(lines, "\n")
	}
	lines := []string{m.header()}
	warnings := m.warnings()
	api := ""
	if m.rate.Limit > 0 {
		api = fmt.Sprintf("API %d/%d", m.rate.Remaining, m.rate.Limit)
	}
	keys := "? help · 0 All · 1–9 project · tab cycle · r refresh"
	if m.cfg.Queue.Enabled() {
		keys += " · q queue"
	}
	footer := muted.Render(align(keys+" · ctrl+c quit", api, w))
	s := m.snapshot
	if m.fullQueue {
		lines = append(lines, m.queueLines(h-2)...)
		warnings = nil
		position := ""
		if m.queueErr == nil && m.maxQueueOffset() > 0 {
			position = fmt.Sprintf("%d–%d of %d", m.queueOffset+1, min(m.queue.Total, m.queueOffset+m.queuePageSize()), m.queue.Total)
		}
		footer = muted.Render(align("? help · q back · ↑/↓ scroll · r refresh · ctrl+c quit", position, w))
	} else if len(s.PerRepo) == 0 {
		reason := "loading…"
		if len(warnings) > 0 {
			reason = warnings[0]
			warnings = warnings[1:]
		}
		lines = append(lines, "", clip("—  "+reason, w))
		for _, warning := range warnings {
			lines = append(lines, bad.Render(clip(warning, w)))
		}
		warnings = nil
		lines = append(lines, m.codexLines()...)
		lines = append(lines, m.queueLines(min(5, h-len(lines)-1))...)
	} else {
		lines = append(lines, m.hero()...)
		usage := m.codexLines()
		room := h - len(lines) - len(usage) - len(warnings) - 1
		chart := spark(s, m.current.Hour())
		axis := "00                    23"
		if w >= 80 {
			for i, label := range []string{accent.Render(chart), muted.Render(axis)} {
				row := i + 2
				if pad := w - lipgloss.Width(lines[row]) - lipgloss.Width(label); pad > 0 {
					lines[row] += strings.Repeat(" ", pad) + label
				}
			}
		} else if room >= 5 {
			lines = append(lines, accent.Render(clip(chart, w)), muted.Render(clip(axis, w)))
			room -= 2
		}
		lines = append(lines, usage...)
		// Leave space for the repo table and, when possible, a recent merge.
		reserve := len(s.PerRepo) + 1
		if len(s.RecentlyMerged) > 0 {
			reserve += 2
		}
		budget := min(room, 6, max(4, room-reserve))
		queue := m.queueLines(budget)
		lines = append(lines, queue...)
		room -= len(queue)
		counts := map[string]int{}
		names := map[string]string{}
		for _, r := range m.views[m.selected].Repos {
			counts[path.Base(r)]++
		}
		for _, r := range s.PerRepo {
			names[r.Repo] = path.Base(r.Repo)
			if counts[names[r.Repo]] > 1 {
				names[r.Repo] = r.Repo
			}
		}
		if room >= 2 {
			rows := table(s.PerRepo[:min(len(s.PerRepo), room-1)], names, w)
			lines = append(lines, rows...)
			room -= len(rows)
		}
		if room >= 2 && len(s.RecentlyMerged) > 0 {
			if room > len(s.RecentlyMerged)+1 {
				lines = append(lines, "")
				room--
			}
			lines = append(lines, muted.Render(clip("Recently merged", w)))
			for _, p := range s.RecentlyMerged[:min(room-1, len(s.RecentlyMerged))] {
				suffix := " (" + age(m.current.Sub(*p.MergedAt)) + " ago)"
				title := fmt.Sprintf("%s #%d %s", names[p.Repo], p.Number, p.Title)
				lines = append(lines, clip(clip(title, w-lipgloss.Width(suffix))+suffix, w))
			}
		}
	}
	for len(lines)+len(warnings)+1 < h {
		lines = append(lines, "")
	}
	for _, warning := range warnings {
		lines = append(lines, bad.Render(clip(warning, w)))
	}
	lines = append(lines, footer)
	lines = lines[:min(h, len(lines))]
	return strings.Join(lines, "\n")
}
