package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PR struct {
	Repo          string `json:"-"`
	Number        int
	Title, Author string
	State         string
	CreatedAt     time.Time  `json:"created_at"`
	ClosedAt      *time.Time `json:"closed_at"`
	MergedAt      *time.Time `json:"merged_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (p PR) Merged() bool { return p.MergedAt != nil }

type RepoData struct {
	Repo                          string
	Created, RecentlyClosed, Open []PR
}

type Result struct {
	Data RepoData
	Err  error
}

type Client struct {
	HTTP       *http.Client
	credential string
	mu         sync.Mutex
	rate       Rate
}

const apiBase = "https://api.github.com"

func NewClient(credential string) *Client {
	return &Client{credential: credential, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

type Rate struct {
	Remaining, Limit int
}

func (c *Client) Rate() Rate {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rate
}

func (c *Client) updateRate(h http.Header) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n, e := strconv.Atoi(h.Get("X-RateLimit-Remaining")); e == nil {
		c.rate.Remaining = n
	}
	if n, e := strconv.Atoi(h.Get("X-RateLimit-Limit")); e == nil {
		c.rate.Limit = n
	}
	if n, e := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); e == nil {
		return time.Unix(n, 0)
	}
	return time.Time{}
}

type APIError struct {
	Repo, Path string
	Status     int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: GET %s: HTTP %d %s", e.Repo, e.Path, e.Status, e.Message)
}

type AuthError struct{ Repo, Path string }

func (e *AuthError) Error() string {
	return fmt.Sprintf("%s: GET %s: HTTP 401 unauthorized", e.Repo, e.Path)
}

type RateLimitError struct {
	Repo    string
	ResetAt time.Time
	Path    string
	Status  int
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%s: GET %s: HTTP %d rate limited until %v", e.Repo, e.Path, e.Status, e.ResetAt)
}

func (c *Client) redact(s string) string {
	if c.credential == "" {
		return s
	}
	return strings.ReplaceAll(s, c.credential, "[redacted]")
}

func (c *Client) responseError(resp *http.Response, repo, path string, reset time.Time) error {
	path = c.redact(path)
	status := resp.StatusCode
	if status == 401 {
		return &AuthError{repo, path}
	}
	retry := resp.Header.Get("Retry-After")
	if status == 429 || (status == 403 && (resp.Header.Get("X-RateLimit-Remaining") == "0" || retry != "")) {
		if reset.IsZero() {
			if seconds, err := strconv.Atoi(retry); err == nil {
				reset = time.Now().Add(time.Duration(seconds) * time.Second)
			} else {
				reset, _ = http.ParseTime(retry)
			}
		}
		return &RateLimitError{repo, reset, path, status}
	}
	var body struct{ Message string }
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		body.Message = ""
	}
	return &APIError{repo, path, status, c.redact(body.Message)}
}

type pull struct {
	PR
	User struct{ Login string }
}

var nextLink = regexp.MustCompile(`<([^>]+)>\s*;\s*rel\s*=\s*"?next\b"?`)

// get keeps the GitHub credential on the HTTPS API origin.
func (c *Client) get(ctx context.Context, u *url.URL, etag string, followRedirects bool) (*http.Response, error) {
	if !atAPI(u) {
		return nil, fmt.Errorf("invalid GitHub API URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if c.credential != "" {
		req.Header.Set("Authorization", "Bearer "+c.credential)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	client := *c.HTTP
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !followRedirects || len(via) >= 10 || !atAPI(next.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return client.Do(req)
}

func atAPI(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == "api.github.com" && u.User == nil
}

func (c *Client) getPage(ctx context.Context, repo string, u *url.URL, dst any) (*url.URL, error) {
	repo = c.redact(repo)
	resp, err := c.get(ctx, u, "", true)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s: GET: %w", repo, ctx.Err())
		}
		return nil, fmt.Errorf("%s: GET %s: request failed", repo, c.redact(u.Path))
	}
	defer resp.Body.Close()
	reset := c.updateRate(resp.Header)
	if resp.StatusCode != http.StatusOK {
		return nil, c.responseError(resp, repo, u.Path, reset)
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return nil, fmt.Errorf("%s: GET: invalid JSON response", repo)
	}
	for _, link := range resp.Header.Values("Link") {
		if match := nextLink.FindStringSubmatch(link); match != nil {
			base := u
			if resp.Request != nil {
				base = resp.Request.URL
			}
			next, err := base.Parse(match[1])
			if err != nil || !atAPI(next) {
				return nil, fmt.Errorf("%s: invalid next page URL", repo)
			}
			return next, nil
		}
	}
	return nil, nil
}

func (c *Client) list(ctx context.Context, repo, state, sort string, since time.Time) ([]PR, error) {
	u, err := url.Parse(apiBase + "/repos/" + repo + "/pulls")
	if err != nil {
		return nil, fmt.Errorf("%s: invalid pulls URL", repo)
	}
	q := url.Values{"state": {state}, "per_page": {"100"}}
	if sort != "" {
		q.Set("sort", sort)
		q.Set("direction", "desc")
	}
	u.RawQuery = q.Encode()
	seen := map[int]bool{}
	pages := map[string]bool{}
	var result []PR
	for u != nil {
		if pages[u.String()] {
			return nil, fmt.Errorf("%s: repeating pulls page", repo)
		}
		pages[u.String()] = true
		var items []pull
		next, err := c.getPage(ctx, repo, u, &items)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			p := item.PR
			if seen[p.Number] || (state == "all" && p.CreatedAt.Before(since)) {
				continue
			}
			if state == "closed" && (p.ClosedAt == nil || p.ClosedAt.Before(since)) {
				continue
			}
			seen[p.Number] = true
			p.Repo = repo
			p.Author = item.User.Login
			result = append(result, p)
		}
		if len(items) > 0 {
			last := items[len(items)-1]
			if (sort == "created" && last.CreatedAt.Before(since)) ||
				(sort == "updated" && last.UpdatedAt.Before(since)) {
				break
			}
		}
		u = next
	}
	return result, nil
}

func (c *Client) FetchRepo(ctx context.Context, repo string, since time.Time) (RepoData, error) {
	data := RepoData{Repo: repo}
	var err error
	if data.Created, err = c.list(ctx, repo, "all", "created", since); err != nil {
		return RepoData{}, err
	}
	if data.RecentlyClosed, err = c.list(ctx, repo, "closed", "updated", since); err != nil {
		return RepoData{}, err
	}
	if data.Open, err = c.list(ctx, repo, "open", "", since); err != nil {
		return RepoData{}, err
	}
	return data, nil
}

func (c *Client) FetchAll(ctx context.Context, repos []string, since time.Time, concurrency int) map[string]Result {
	results := make(map[string]Result)
	jobs := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range min(len(repos), max(1, concurrency)) {
		wg.Go(func() {
			for repo := range jobs {
				data, err := c.FetchRepo(ctx, repo, since)
				mu.Lock()
				results[repo] = Result{data, err}
				mu.Unlock()
			}
		})
	}
	for _, repo := range repos {
		jobs <- repo
	}
	close(jobs)
	wg.Wait()
	return results
}
