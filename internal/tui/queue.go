package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gregmushen/mergetop/internal/github"
)

func QueueSummary(q github.Queue, err error, now time.Time) string {
	if err != nil {
		return "queue unavailable: " + clean(err.Error())
	}
	if q.Stages == nil {
		return "queue unavailable: no data"
	}
	parts := []string{fmt.Sprintf("Queue %d", q.Total)}
	for _, s := range q.Stages {
		parts = append(parts, fmt.Sprintf("%s %d", clip(s.Name, 32), s.Count))
	}
	parts = append(parts, "updated "+age(max(0, now.Sub(q.UpdatedAt)))+" ago")
	return strings.Join(parts, " · ")
}

func QueueItems(q github.Queue) []string {
	var lines []string
	for _, s := range q.Stages {
		for _, item := range s.Items {
			lines = append(lines, fmt.Sprintf("  %-10s %-7s %-12s %s", clip(s.Name, 32), clip(item.ID, 24), clip(item.Repo, 40), clip(item.Title, 120)))
		}
	}
	return lines
}

// The expanded view reserves a header, queue summary and footer.
func (m *Model) queuePageSize() int { return max(1, m.height-3) }

func (m *Model) maxQueueOffset() int {
	return max(0, m.queue.Total-m.queuePageSize())
}

func (m *Model) queueLines(room int) []string {
	if room < 1 || !m.cfg.Queue.Enabled() || m.updated.IsZero() {
		return nil
	}
	summary := clip(QueueSummary(m.queue, m.queueErr, m.current), m.width)
	unavailable := m.queueErr != nil || m.queue.Stages == nil
	style := accent
	if unavailable {
		style = bad
	}
	lines := []string{style.Render(summary)}
	room -= len(lines)
	if unavailable || room == 0 {
		return lines
	}
	items := QueueItems(m.queue)
	if m.fullQueue {
		items = items[m.queueOffset:]
	}
	more := !m.fullQueue && len(items) > room && room > 0
	if more {
		room--
	}
	for _, line := range items[:min(room, len(items))] {
		lines = append(lines, clip(line, m.width))
	}
	if more {
		lines = append(lines, muted.Render(clip(fmt.Sprintf("  +%d more", len(items)-room), m.width)))
	}
	return lines
}
