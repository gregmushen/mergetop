package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	testZone = time.FixedZone("PST", -8*60*60)
	testNow  = time.Date(2026, 12, 12, 12, 0, 0, 0, testZone)
)

func TestRead(t *testing.T) {
	u := Read("testdata/sessions", testNow, testZone)
	if want := (Totals{Total: 200, Input: 160, Cached: 45, Output: 40}); u.Today == nil || *u.Today != want {
		t.Fatalf("today = %+v (%s), want %+v", u.Today, u.TodayProblem, want)
	}
	if !u.LimitAt.Equal(testNow.Add(-2*time.Minute)) || u.Primary == nil ||
		u.Primary.UsedPercent != 24 || u.Primary.WindowMinutes != 10080 || u.Primary.ResetsAt.Unix() != 1797357600 ||
		u.Secondary == nil || u.Secondary.UsedPercent != 12.5 || u.Secondary.WindowMinutes != 300 {
		t.Fatalf("limits = %+v, %+v at %s", u.Primary, u.Secondary, u.LimitAt)
	}
}

func writeLog(t *testing.T, dir, name, contents string, modified time.Time) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, modified, modified); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestReadActiveOlderSession(t *testing.T) {
	dir := t.TempDir()
	legacy, err := os.ReadFile("testdata/sessions/2026/12/12/rollout-legacy.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	writeLog(t, dir, "2026/12/12/rollout-legacy.jsonl", string(legacy), testNow.Add(-time.Hour))
	const activeLog = "2026/12/09/rollout-active.jsonl"
	active, err := os.ReadFile("testdata/active-sessions/" + activeLog)
	if err != nil {
		t.Fatal(err)
	}
	yesterdayStart := time.Date(2026, 12, 11, 0, 0, 0, 0, testZone)
	writeLog(t, dir, activeLog, string(active), yesterdayStart)
	ignored := strings.NewReplacer("19:59:00", "20:00:00", "1170", "1220", "1250", "1300").Replace(string(active))
	writeLog(t, dir, "2026/12/12/rollout-stale.jsonl", ignored, yesterdayStart.Add(-time.Second))
	writeLog(t, dir, "2026/11/11/rollout-outside-lookback.jsonl", ignored, testNow)
	auth := writeLog(t, dir, "auth.json", ignored, testNow.Add(time.Minute))
	if err := os.Symlink(auth, filepath.Join(dir, "2026/12/12/rollout-link.jsonl")); err != nil {
		t.Fatal(err)
	}
	u := Read(dir, testNow, testZone)
	want := Totals{Total: 210, Input: 160, Cached: 35, Output: 50}
	if u.Today == nil || *u.Today != want || !u.LimitAt.Equal(testNow.Add(-time.Minute)) ||
		u.Primary == nil || u.Primary.UsedPercent != 7 || u.Secondary != nil {
		t.Fatalf("today = %+v (%s), want %+v, primary = %+v, secondary = %+v, at %s", u.Today, u.TodayProblem, want, u.Primary, u.Secondary, u.LimitAt)
	}
}

func TestReadSkipsOversizedLineAndHandlesUnavailableData(t *testing.T) {
	dir := t.TempDir()
	const valid = `{"timestamp":"2026-12-12T19:59:00Z","type":"token_count","info":{"total_token_usage":{"input_tokens":3,"cached_input_tokens":0,"output_tokens":1,"total_tokens":4}}}`
	const dayLog = "sessions/2026/12/12/rollout-test.jsonl"
	t.Setenv("CODEX_HOME", dir)
	oversized := strings.Repeat(" ", maxLine) + strings.Replace(valid, "19:59:00", "20:00:00", 1)
	writeLog(t, dir, dayLog, oversized+"\n"+valid, testNow)
	u := Read("", testNow, testZone)
	if u.Today == nil || *u.Today != (Totals{Total: 4, Input: 3, Output: 1}) ||
		u.Primary != nil || !u.LimitAt.Equal(testNow.Add(-time.Minute)) {
		t.Fatalf("today = %+v (%s), limits = %+v at %s", u.Today, u.TodayProblem, u.Primary, u.LimitAt)
	}
	for _, contents := range []string{
		`{"timestamp":"2026-12-12T19:59:00Z","type":"new_event_format"}`,
		strings.Replace(valid, "total_tokens", "renamed_total", 1),
	} {
		writeLog(t, dir, dayLog, contents, testNow)
		u = Read("", testNow, testZone)
		if u.Today != nil || u.TodayProblem == "" {
			t.Fatalf("unknown totals treated as known: %+v", u)
		}
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", dir)
	writeLog(t, dir, ".codex/"+dayLog, valid, testNow)
	if u := Read("", testNow, testZone); u.Today == nil || u.Today.Total != 4 {
		t.Fatalf("home fallback: %+v", u)
	}
}
