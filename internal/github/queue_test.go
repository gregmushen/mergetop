package github

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const oneItem = `{"version":1,"updated_at":"2026-12-12T17:05:00+00:00","total":1,"stages":[{"name":"Open PR","count":1,"items":[{"id":"T-1","repo":"api","title":"Search","stage":"Review","agent":"bot","extra":5}]},{"name":"Built","count":0,"items":[]}],"agents":[{"name":"bot","idle_s":2,"started":0}],"extra":"ignored","Version":2}`
const emptyQueue = `{"version":1,"updated_at":"2026-12-12T17:05:00Z","total":0,"stages":[]}`

func TestParseQueue(t *testing.T) {
	q, err := parseQueue([]byte(oneItem))
	if err != nil || q.Total != 1 || !q.UpdatedAt.Equal(time.Date(2026, 12, 12, 17, 5, 0, 0, time.UTC)) ||
		len(q.Stages) != 2 || q.Stages[0].Name != "Open PR" || q.Stages[0].Items[0] != (QueueItem{"T-1", "api", "Search"}) ||
		q.Stages[1].Items == nil {
		t.Fatal(q, err)
	}
	if q, err = parseQueue([]byte(emptyQueue)); err != nil || q.Stages == nil || q.Total != 0 {
		t.Fatal(q, err)
	}
	for _, tc := range []struct{ before, after string }{
		{`"version":1,`, ""},
		{`"version":1`, `"version":2`},
		{`"version":1`, `"version":1.0`},
		{`"version":1`, `"version":"1"`},
		{`"total":1`, `"total":null`},
		{`"total":1`, `"total":2`},
		{`"total":1`, `"total":-1`},
		{`"total":1`, `"total":1001`},
		{`"total":1,`, ""},
		{`"count":0,`, ""},
		{`"count":1`, `"count":0`},
		{`"name":"Open PR"`, `"name":""`},
		{`"items":[]`, `"items":null`},
		{`"items":[]`, `"items":{}`},
		{`"id":"T-1",`, ""},
		{`"repo":"api"`, `"repo":" "`},
		{`"title":"Search"`, `"title":null`},
		{`"title":"Search"`, `"title":"` + string([]byte{0xff}) + `"`},
		{`"stage":"Review"`, `"stage":false`},
		{`"agent":"bot"`, `"agent":null`},
		{`"idle_s":2`, `"idle_s":2.5`},
		{`[{"name":"bot","idle_s":2,"started":0}]`, `[null]`},
		{`[{"name":"bot","idle_s":2,"started":0}]`, `null`},
		{"+00:00", ""},
		{"+00:00", "+24:00"},
	} {
		if _, err := parseQueue([]byte(strings.Replace(oneItem, tc.before, tc.after, 1))); err == nil {
			t.Errorf("accepted substitution %q -> %q", tc.before, tc.after)
		}
	}
	for _, input := range []string{"{", "null", "{}", emptyQueue + "{}", strings.Replace(emptyQueue, "[]", "null", 1)} {
		if _, err := parseQueue([]byte(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, n := range []int{maxQueueItems, maxQueueItems + 1} {
		item := `{"id":"Q","repo":"r","title":"t"}`
		items := strings.Repeat(item+",", n-1) + item
		doc := fmt.Sprintf(`{"version":1,"updated_at":"2026-12-12T17:05:00Z","total":%d,"stages":[{"name":"Build","count":%d,"items":[%s]}]}`, min(n, maxQueueItems), n, items)
		if _, err := parseQueue([]byte(doc)); (err == nil) != (n == maxQueueItems) {
			t.Errorf("unexpected result for %d items: %v", n, err)
		}
	}
}

func paddedQueue(size int) string { return emptyQueue + strings.Repeat(" ", size-len(emptyQueue)) }

func TestQueueFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.json")
	if _, err := ReadQueueFile(path); err == nil || strings.Contains(err.Error(), path) {
		t.Fatal(err)
	}
	for _, size := range []int{maxQueueBytes, maxQueueBytes + 1} {
		if err := os.WriteFile(path, []byte(paddedQueue(size)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadQueueFile(path); (err == nil) != (size == maxQueueBytes) {
			t.Errorf("unexpected result for %d bytes: %v", size, err)
		}
	}
}

func TestQueueHTTPS(t *testing.T) {
	for _, tc := range []struct {
		name, start, redirect, body, want string
		requests                          int
	}{
		{"direct", "https://first.test", "", oneItem, "", 1},
		{"redirect", "https://first.test", "https://second.test", oneItem, "", 2},
		{"oversized", "https://first.test", "", paddedQueue(maxQueueBytes + 1), "too large", 1},
		{"plain HTTP", "http://first.test", "", oneItem, "HTTPS", 0},
		{"userinfo", "https://name@first.test", "", oneItem, "userinfo", 0},
		{"downgrade", "https://first.test", "http://second.test", oneItem, "request failed", 1},
		{"redirect userinfo", "https://first.test", "https://name@second.test", oneItem, "request failed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tr := localTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.User != nil || r.Header.Get("Authorization") != "" ||
					r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
					t.Errorf("unexpected request: %s %s %v", r.Method, r.URL, r.Header)
				}
				if tc.redirect != "" && r.URL.Host == "first.test" {
					w.Header().Set("Location", tc.redirect+"/queue.json")
					w.WriteHeader(http.StatusFound)
					return
				}
				fmt.Fprint(w, tc.body)
			})}
			q, err := fetchQueueURL(t.Context(), tc.start+"/queue.json?private=query", tr)
			if calls != tc.requests || (tc.want == "" && (err != nil || q.Total != 1)) ||
				(tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private=query"))) {
				t.Fatal(calls, q, err)
			}
		})
	}
}

func TestQueueGistResponse(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"files":{}}`, "missing queue.json"},
		{`{"files":{"queue.json":{"truncated":true,"raw_url":"https://omit.test"}}}`, "truncated queue.json"},
		{fmt.Sprintf(`{"files":{"queue.json":{"content":%q}}}`, paddedQueue(maxQueueBytes+1)), "queue.json exceeds 256 KiB"},
		{strings.Repeat(" ", maxGistBytes+1), "Gist response is too large"},
		{`{"files":{"queue.json":{"content":"))"}}}`, "invalid queue.json"},
		{fmt.Sprintf(`{"files":{"queue.json":{"content":%q}}}`, paddedQueue(maxQueueBytes)), ""},
	} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/gists/abc123" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			io.WriteString(w, tc.body)
		})
		q, err := c.FetchQueueGist(t.Context(), "abc123", Queue{})
		if tc.want == "" {
			if err != nil || q.Stages == nil {
				t.Fatal(q, err)
			}
		} else if err == nil || err.Error() != tc.want {
			t.Errorf("wanted %q, got %v", tc.want, err)
		}
	}
}

func TestQueueReferencePublisher(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("reference publisher requires Python 3")
	}
	cmd := exec.Command(python, "../../examples/queue-from-tsv")
	cmd.Stdin = strings.NewReader("Review PR\tQ-42\texample-org/widgets\tCafé\nBuild\tQ-43\twidgets\tAdd tests\nReview PR\tQ-44\twidgets\tFix spacing\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	q, err := parseQueue(out)
	if err != nil || q.Total != 3 || len(q.Stages) != 2 || q.Stages[0].Name != "Review PR" ||
		q.Stages[0].Items[0].Title != "Café" || q.Stages[0].Items[1].ID != "Q-44" ||
		q.UpdatedAt.Location() != time.UTC {
		t.Fatal(q, err)
	}
}
