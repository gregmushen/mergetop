package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gregmushen/mergetop/internal/config"
)

const (
	maxQueueBytes = 256 * 1024
	maxQueueItems = 1000
	// Allow for JSON escaping of the snapshot and the surrounding Gist metadata.
	maxGistBytes = 6*maxQueueBytes + 64*1024
)

type Queue struct {
	UpdatedAt time.Time
	Total     int
	Stages    []QueueStage
	etag      string
	gist      string
}

type QueueStage struct {
	Name  string
	Count int
	Items []QueueItem
}

type QueueItem struct {
	ID    string `json:"id"`
	Repo  string `json:"repo"`
	Title string `json:"title"`
}

type queueObject map[string]json.RawMessage

func queueField[T any](obj queueObject, key string, dest *T) bool {
	value, ok := obj[key]
	return ok && string(value) != "null" && json.Unmarshal(value, dest) == nil
}

func optionalQueueField[T any](obj queueObject, key string) bool {
	_, ok := obj[key]
	return !ok || queueField(obj, key, new(T))
}

func queueText(obj queueObject, key string, dest *string) bool {
	return queueField(obj, key, dest) && strings.TrimSpace(*dest) != ""
}

var queueTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseQueue(content []byte) (Queue, error) {
	if len(content) > maxQueueBytes {
		return Queue{}, errors.New("queue.json exceeds 256 KiB")
	}
	var doc queueObject
	if !utf8.Valid(content) || json.Unmarshal(content, &doc) != nil || doc == nil {
		return Queue{}, errors.New("invalid queue.json")
	}
	var version int
	if !queueField(doc, "version", &version) || version != 1 {
		return Queue{}, errors.New("queue.json requires version 1")
	}
	var stamp string
	if !queueField(doc, "updated_at", &stamp) {
		return Queue{}, errors.New("invalid queue.json updated_at")
	}
	stamp = strings.ToUpper(stamp)
	updated, err := time.Parse(time.RFC3339, stamp)
	if err != nil || !queueTimestamp.MatchString(stamp) {
		return Queue{}, errors.New("invalid queue.json updated_at")
	}
	var total int
	var stages []queueObject
	if !queueField(doc, "total", &total) || total < 0 || !queueField(doc, "stages", &stages) {
		return Queue{}, errors.New("invalid queue.json total or stages")
	}
	if total > maxQueueItems {
		return Queue{}, errors.New("queue.json exceeds 1,000 items")
	}
	if !validAgents(doc) {
		return Queue{}, errors.New("invalid queue.json agents")
	}
	q := Queue{UpdatedAt: updated, Stages: make([]QueueStage, 0, len(stages))}
	for _, stage := range stages {
		var s QueueStage
		var items []queueObject
		if !queueText(stage, "name", &s.Name) || !queueField(stage, "items", &items) ||
			!queueField(stage, "count", &s.Count) || s.Count != len(items) {
			return Queue{}, errors.New("invalid queue.json stage")
		}
		if s.Count > maxQueueItems-q.Total {
			return Queue{}, errors.New("queue.json exceeds 1,000 items")
		}
		s.Items = make([]QueueItem, 0, s.Count)
		for _, item := range items {
			var i QueueItem
			if !queueText(item, "id", &i.ID) || !queueText(item, "repo", &i.Repo) || !queueText(item, "title", &i.Title) ||
				!optionalQueueField[string](item, "stage") || !optionalQueueField[string](item, "agent") {
				return Queue{}, errors.New("invalid queue.json item")
			}
			s.Items = append(s.Items, i)
		}
		q.Stages = append(q.Stages, s)
		q.Total += s.Count
	}
	if q.Total != total {
		return Queue{}, errors.New("inconsistent queue.json total")
	}
	return q, nil
}

func validAgents(doc queueObject) bool {
	if _, ok := doc["agents"]; !ok {
		return true
	}
	var agents []queueObject
	if !queueField(doc, "agents", &agents) {
		return false
	}
	for _, agent := range agents {
		if agent == nil || !optionalQueueField[int64](agent, "idle_s") || !optionalQueueField[int64](agent, "started") {
			return false
		}
		for _, key := range []string{"name", "kind", "state", "item", "doing"} {
			if !optionalQueueField[string](agent, key) {
				return false
			}
		}
	}
	return true
}

func readBounded(r io.Reader, limit int, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", name)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s is too large", name)
	}
	return data, nil
}

func readQueue(r io.Reader) (Queue, error) {
	data, err := readBounded(r, maxQueueBytes, "queue.json")
	if err != nil {
		return Queue{}, err
	}
	return parseQueue(data)
}

func ReadQueueFile(path string) (Queue, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Queue{}, errors.New("queue file does not exist")
	}
	if err != nil {
		return Queue{}, errors.New("cannot access queue file")
	}
	if !info.Mode().IsRegular() {
		return Queue{}, errors.New("expected a regular queue file")
	}
	f, err := os.Open(path)
	if err != nil {
		return Queue{}, errors.New("cannot open queue file")
	}
	defer f.Close()
	return readQueue(f)
}

func FetchQueueURL(ctx context.Context, address string) (Queue, error) {
	return fetchQueueURL(ctx, address, nil)
}

func fetchQueueURL(ctx context.Context, address string, transport http.RoundTripper) (Queue, error) {
	u, err := config.HTTPSURL(address)
	if err != nil {
		return Queue{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Queue{}, errors.New("invalid queue URL")
	}
	client := http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if !config.IsHTTPS(next.URL) || len(via) >= 10 {
				return errors.New("invalid queue redirect")
			}
			next.Header.Del("Referer")
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return Queue{}, errors.New("queue URL request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Queue{}, fmt.Errorf("queue URL HTTP %d", resp.StatusCode)
	}
	return readQueue(resp.Body)
}

func (c *Client) FetchQueueGist(ctx context.Context, gist string, cached Queue) (Queue, error) {
	if gist != cached.gist {
		cached = Queue{}
	}
	if gist == "." || gist == ".." || gist == "" {
		return Queue{}, errors.New("invalid Gist ID")
	}
	u, err := url.Parse(apiBase + "/gists/" + url.PathEscape(gist))
	if err != nil {
		return Queue{}, errors.New("invalid Gist ID")
	}
	resp, err := c.get(ctx, u, cached.etag, false)
	if err != nil {
		return Queue{}, errors.New("Gist request failed")
	}
	defer resp.Body.Close()
	c.updateRate(resp.Header)
	switch {
	case resp.StatusCode == http.StatusNotModified && cached.etag != "":
		return cached, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return Queue{}, errors.New("HTTP 401 unauthorized")
	case resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != ""):
		return Queue{}, fmt.Errorf("HTTP %d rate limited", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return Queue{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := readBounded(resp.Body, maxGistBytes, "Gist response")
	if err != nil {
		return Queue{}, err
	}
	var g struct {
		Files map[string]*struct {
			Content   string
			Truncated bool
		}
	}
	if !utf8.Valid(body) || json.Unmarshal(body, &g) != nil {
		return Queue{}, errors.New("invalid Gist response")
	}
	f := g.Files["queue.json"]
	if f == nil {
		return Queue{}, errors.New("missing queue.json")
	}
	if f.Truncated {
		return Queue{}, errors.New("truncated queue.json")
	}
	q, err := parseQueue([]byte(f.Content))
	if err != nil {
		return Queue{}, err
	}
	q.etag, q.gist = resp.Header.Get("ETag"), gist
	return q, nil
}
