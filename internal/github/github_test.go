package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const credential = "fixture-credential"

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	checked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+credential {
			t.Error("expected authenticated GET")
		}
		handler(w, r)
	})
	c := NewClient(credential)
	c.HTTP.Transport = localTransport{checked}
	return c
}

func TestFetchRepo(t *testing.T) {
	const boundary = "2026-06-01T00:00:00Z"
	const old = "2026-05-31T23:59:59Z"
	since, _ := time.Parse(time.RFC3339, boundary)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		state := q.Get("state")
		sort := map[string]string{"all": "created", "closed": "updated", "open": ""}[state]
		if r.URL.Path != "/repos/o/r/pulls" || q.Get("per_page") != "100" || q.Get("sort") != sort || sort != "" && q.Get("direction") != "desc" {
			t.Errorf("bad request %s", r.URL)
		}
		page, _ := strconv.Atoi(q.Get("page"))
		if page == 0 {
			page = 1
		}
		if page < 3 {
			q.Set("page", strconv.Itoa(page+1))
			w.Header().Set("Link", fmt.Sprintf(`</first>; rel="first", <https://%s%s?%s>; rel="next", </last>; rel="last"`, r.Host, r.URL.Path, q.Encode()))
		}
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(100-page))
		w.Header().Set("X-RateLimit-Limit", "100")
		w.Header().Set("X-RateLimit-Reset", "1800000000")
		switch state + strconv.Itoa(page) {
		case "all1":
			fmt.Fprintf(w, `[{"number":3,"created_at":"%s"}]`, boundary)
		case "all2":
			fmt.Fprintf(w, `[{"number":3,"created_at":"%s"},{"number":2,"created_at":"%s"},{"number":1,"created_at":"%s"}]`, boundary, boundary, old)
		case "closed1":
			fmt.Fprintf(w, `[{"number":4,"closed_at":"%s","updated_at":"%s"}]`, old, boundary)
		case "closed2":
			fmt.Fprintf(w, `[{"number":1,"title":"fix","user":{"login":"someone"},"state":"closed","created_at":"%s","updated_at":"%s","merged_at":"%s","closed_at":"%s"},{"number":5,"updated_at":"%s"}]`, old, boundary, boundary, boundary, old)
		case "open1", "open2", "open3":
			fmt.Fprintf(w, `[{"number":6,"state":"open"},{"number":%d,"state":"open","created_at":"%s"}]`, 6+page, old)
		default:
			t.Errorf("unexpected page %s", r.URL)
			http.Error(w, "unexpected", 500)
		}
	})
	d, err := c.FetchRepo(t.Context(), "o/r", since)
	if err != nil {
		t.Fatal(err)
	}
	if d.Repo != "o/r" || len(d.Created) != 2 || d.Created[1].Number != 2 || len(d.RecentlyClosed) != 1 || len(d.Open) != 4 || d.Open[3].Number != 9 {
		t.Fatalf("%+v", d)
	}
	p := d.RecentlyClosed[0]
	if p.Repo != "o/r" || p.Number != 1 || p.Title != "fix" || p.Author != "someone" || p.State != "closed" || !p.Merged() || !p.MergedAt.Equal(since) || p.ClosedAt == nil || !p.ClosedAt.Equal(since) || !p.UpdatedAt.Equal(since) || !p.CreatedAt.Equal(since.Add(-time.Second)) {
		t.Fatalf("%+v", p)
	}
	if rate := c.Rate(); rate.Remaining != 97 || rate.Limit != 100 {
		t.Fatal(rate)
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		status                                 int
		remaining, retry, reset, body, message string
	}{
		{401, "", "", "", credential, ""},
		{403, "0", "", "1800000000", credential, ""},
		{429, "", "60", "", credential, ""},
		{403, "5", "", "", `{"message":"forbidden"}`, "forbidden"},
		{500, "", "", "", `{"message":"unavailable","details":"fixture-credential"}`, "unavailable"},
		{502, "", "", "", credential, ""},
		{503, "", "", "", `{"message":"fixture-credential"}`, "[redacted]"},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range map[string]string{"X-RateLimit-Remaining": tc.remaining, "X-RateLimit-Reset": tc.reset, "Retry-After": tc.retry} {
					if v != "" {
						w.Header().Set(k, v)
					}
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			start := time.Now()
			_, err := c.FetchRepo(t.Context(), "o/r", time.Time{})
			if err == nil || strings.Contains(err.Error(), credential) || !strings.Contains(err.Error(), "o/r") || !strings.Contains(err.Error(), strconv.Itoa(tc.status)) {
				t.Fatalf("unsafe or incomplete error for %d", tc.status)
			}
			switch {
			case tc.status == 401:
				if _, ok := err.(*AuthError); !ok {
					t.Fatalf("got %T", err)
				}
			case tc.remaining == "0" || tc.retry != "":
				e, ok := err.(*RateLimitError)
				if !ok || e.Repo != "o/r" {
					t.Fatal(err)
				}
				if tc.reset != "" {
					if e.ResetAt.Unix() != 1800000000 {
						t.Fatal(e)
					}
				} else if e.ResetAt.Before(start.Add(time.Minute)) || e.ResetAt.After(time.Now().Add(time.Minute)) {
					t.Fatal(e)
				}
			default:
				e, ok := err.(*APIError)
				if !ok || e.Status != tc.status || e.Path != "/repos/o/r/pulls" || e.Message != tc.message || e.Repo != "o/r" {
					t.Fatalf("unexpected API error for %d", tc.status)
				}
			}
		})
	}
}

func TestFetchAll(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/bad/pulls" {
			http.Error(w, credential, 500)
			return
		}
		fmt.Fprint(w, "[]")
	})
	results := c.FetchAll(t.Context(), []string{"o/good", "o/bad", "o/also-good"}, time.Time{}, 2)
	if len(results) != 3 || results["o/bad"].Err == nil || strings.Contains(results["o/bad"].Err.Error(), credential) {
		t.Fatal("missing or unsafe failure")
	}
	for _, repo := range []string{"o/good", "o/also-good"} {
		if r := results[repo]; r.Err != nil || r.Data.Repo != repo {
			t.Fatal(r)
		}
	}
}

type localTransport struct{ http.Handler }

func (h localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

func TestNextPageFailure(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/r/pulls" {
			w.Header().Set("Link", `</fixture-credential>; rel="next"`)
			fmt.Fprint(w, `[{"number":1}]`)
			return
		}
		w.WriteHeader(500)
		fmt.Fprint(w, `{"message":"second page failed"}`)
	})
	_, err := c.FetchRepo(t.Context(), "o/r", time.Time{})
	e, ok := err.(*APIError)
	if !ok || e.Status != 500 || e.Message != "second page failed" || strings.Contains(err.Error(), credential) {
		t.Fatal("expected sanitized page failure")
	}
}

func TestGitHubRedirectStaysOnAPI(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Host != "api.github.com" {
			t.Errorf("GitHub credential sent to %s", r.URL.Host)
		}
		switch r.URL.Path {
		case "/repos/o/r/pulls":
			w.Header().Set("Location", "/repos/o/new/pulls")
		case "/repos/o/new/pulls":
			w.Header().Set("Location", "https://outside.test/pulls")
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusMovedPermanently)
	})
	_, err := c.FetchRepo(t.Context(), "o/r", time.Time{})
	if calls != 2 || err == nil || strings.Contains(err.Error(), "outside.test") {
		t.Fatal(calls, err)
	}
}
