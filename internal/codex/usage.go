package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gregmushen/mergetop/internal/metrics"
)

const (
	maxLine      = 1 << 20
	lookbackDays = 30
)

type Source func(time.Time, *time.Location) Usage

type Usage struct {
	DayStart           time.Time
	Today              *Totals
	TodayProblem       string
	LimitAt            time.Time
	Primary, Secondary *Limit
}

type Totals struct {
	Total, Input, Cached, Output int64
}

type Limit struct {
	UsedPercent   float64
	WindowMinutes int64
	ResetsAt      time.Time
}

type logFile struct {
	name string
	info fs.FileInfo
}

// Read opens session logs under the supplied sessions directory. With no
// override, the directory is derived from CODEX_HOME or the user's home.
func Read(dir string, now time.Time, loc *time.Location) Usage {
	w := metrics.Windows(now, loc)
	u := Usage{DayStart: w.TodayStart}
	if dir == "" {
		home := os.Getenv("CODEX_HOME")
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				u.TodayProblem = "cannot resolve sessions directory"
				return u
			}
			home = filepath.Join(home, ".codex")
		}
		dir = filepath.Join(home, "sessions")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		u.TodayProblem = "cannot open sessions directory"
		return u
	}
	defer root.Close()

	daily, newest, err := sessionFiles(root.FS(), w)
	if err != nil {
		u.TodayProblem = "cannot list session logs"
		return u
	}
	var sum Totals
	known := false
	reader := bufio.NewReaderSize(nil, maxLine+1)
	for _, file := range daily {
		before, current, latest, err := scan(root, file, reader, w)
		u.setLimit(latest)
		switch {
		case err != nil:
			u.TodayProblem = "cannot read session log"
		case !current.at.IsZero() && !sum.addGrowth(before, current):
			u.TodayProblem = "unrecognized token totals"
		case current.totals != nil:
			known = true
		}
	}
	if len(daily) == 0 && newest.name != "" {
		_, _, latest, err := scan(root, newest, reader, w)
		if err == nil {
			u.setLimit(latest)
		}
	}
	if u.TodayProblem == "" {
		if known {
			u.Today = &sum
		} else {
			u.TodayProblem = "no readable token totals today"
		}
	}
	return u
}

// Directory dates bound the walk. File modification times identify sessions
// that may have been active today, regardless of when they started.
func sessionFiles(files fs.FS, w metrics.Win) ([]logFile, logFile, error) {
	layouts := [...]string{"2006", "2006/01", "2006/01/02"}
	oldest := w.TodayStart.AddDate(0, 0, -lookbackDays)
	var daily []logFile
	var newest logFile
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if entry.IsDir() {
			depth := strings.Count(name, "/")
			if depth >= len(layouts) {
				return fs.SkipDir
			}
			layout := layouts[depth]
			if date, err := time.Parse(layout, name); err != nil || date.Format(layout) != name || name < oldest.Format(layout) {
				return fs.SkipDir
			}
			return nil
		}
		base := entry.Name()
		if strings.Count(name, "/") != 3 || !entry.Type().IsRegular() ||
			!strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file := logFile{name, info}
		if !info.ModTime().Before(w.YesterdayStart) {
			daily = append(daily, file)
		}
		if newest.info == nil || !info.ModTime().Before(newest.info.ModTime()) {
			newest = file
		}
		return nil
	})
	return daily, newest, err
}

type event struct {
	at                 time.Time
	totals             *Totals
	invalidTotals      bool
	primary, secondary *Limit
}

func (u *Usage) setLimit(e event) {
	if !e.at.IsZero() && !e.at.Before(u.LimitAt) {
		u.LimitAt, u.Primary, u.Secondary = e.at, e.primary, e.secondary
	}
}

func scan(root *os.Root, file logFile, reader *bufio.Reader, w metrics.Win) (before, today, latest event, err error) {
	f, err := root.Open(file.name)
	if err != nil {
		return before, today, latest, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return before, today, latest, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(file.info, info) {
		return before, today, latest, errors.New("session log changed")
	}
	reader.Reset(io.LimitReader(f, file.info.Size()))
	for {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// Discard the rest of an oversized record before reading the next one.
			for err == bufio.ErrBufferFull {
				_, err = reader.ReadSlice('\n')
			}
			line = nil
		}
		if err != nil && err != io.EOF {
			return before, today, latest, err
		}
		if e := parseEvent(line); !e.at.IsZero() {
			if !e.at.Before(latest.at) {
				latest = e
			}
			if e.totals != nil || e.invalidTotals {
				switch {
				case e.at.Before(w.TodayStart) && !e.at.Before(before.at):
					before = e
				case !e.at.Before(w.TodayStart) && e.at.Before(w.TomorrowStart) && !e.at.Before(today.at):
					today = e
				}
			}
		}
		if err == io.EOF {
			return before, today, latest, nil
		}
	}
}

type eventFields struct {
	Type   string          `json:"type"`
	Info   json.RawMessage `json:"info"`
	Limits json.RawMessage `json:"rate_limits"`
}

func parseEvent(line []byte) event {
	var record struct {
		eventFields
		Timestamp time.Time    `json:"timestamp"`
		Payload   *eventFields `json:"payload"`
	}
	if len(bytes.TrimSuffix(line, []byte{'\n'})) > maxLine || json.Unmarshal(line, &record) != nil ||
		record.Timestamp.IsZero() {
		return event{}
	}
	fields := record.eventFields
	if record.Payload != nil && (fields.Type == "event_msg" || fields.Type == "token_count") {
		fields = *record.Payload
		if fields.Type == "" {
			fields.Type = record.Type
		}
	}
	if fields.Type != "token_count" {
		return event{}
	}
	e := event{at: record.Timestamp}
	if len(fields.Info) > 0 && !bytes.Equal(fields.Info, []byte("null")) {
		e.totals = parseTotals(fields.Info)
		e.invalidTotals = e.totals == nil
	}
	var limits struct {
		Primary, Secondary json.RawMessage
	}
	if json.Unmarshal(fields.Limits, &limits) == nil {
		e.primary, e.secondary = parseLimit(limits.Primary), parseLimit(limits.Secondary)
	}
	return e
}

func parseTotals(info json.RawMessage) *Totals {
	var v struct {
		Totals struct {
			Total  *int64 `json:"total_tokens"`
			Input  *int64 `json:"input_tokens"`
			Cached *int64 `json:"cached_input_tokens"`
			Output *int64 `json:"output_tokens"`
		} `json:"total_token_usage"`
	}
	if json.Unmarshal(info, &v) != nil {
		return nil
	}
	t := v.Totals
	for _, n := range []*int64{t.Total, t.Input, t.Cached, t.Output} {
		if n == nil || *n < 0 {
			return nil
		}
	}
	return &Totals{Total: *t.Total, Input: *t.Input, Cached: *t.Cached, Output: *t.Output}
}

func parseLimit(data json.RawMessage) *Limit {
	var v struct {
		UsedPercent   *float64 `json:"used_percent"`
		WindowMinutes int64    `json:"window_minutes"`
		ResetsAt      int64    `json:"resets_at"`
	}
	if json.Unmarshal(data, &v) != nil || v.UsedPercent == nil || *v.UsedPercent < 0 ||
		v.WindowMinutes <= 0 || v.ResetsAt <= 0 {
		return nil
	}
	return &Limit{*v.UsedPercent, v.WindowMinutes, time.Unix(v.ResetsAt, 0)}
}

func (sum *Totals) addGrowth(before, today event) bool {
	if before.invalidTotals || today.invalidTotals {
		return false
	}
	base := Totals{}
	if before.totals != nil {
		base = *before.totals
	}
	last := *today.totals
	for _, c := range []struct {
		sum        *int64
		last, base int64
	}{
		{&sum.Total, last.Total, base.Total},
		{&sum.Input, last.Input, base.Input},
		{&sum.Cached, last.Cached, base.Cached},
		{&sum.Output, last.Output, base.Output},
	} {
		delta := c.last - c.base
		if delta < 0 || delta > math.MaxInt64-*c.sum {
			return false
		}
		*c.sum += delta
	}
	return true
}
