package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestJudge(t *testing.T) {
	refused := errors.New("connection refused")
	cases := []struct {
		name   string
		status int
		err    error
		want   string
	}{
		{"a page", 200, nil, Up},
		{"a login wall", 401, nil, Up},
		{"forbidden", 403, nil, Up},
		{"a redirect that went no further", 302, nil, Up},
		{"not found", 404, nil, Down},
		{"no content is not a page", 204, nil, Down},
		{"bad request", 400, nil, Down},
		{"server error", 500, nil, Down},
		{"bad gateway: the proxy is up, the app is not", 502, nil, Down},
		{"no answer", 0, refused, Down},
		{"an error wins over a status", 200, refused, Down},
	}
	for _, c := range cases {
		if got := Judge(c.status, c.err); got != c.want {
			t.Errorf("%s: Judge(%d, %v) = %q, want %q", c.name, c.status, c.err, got, c.want)
		}
	}
}

// scripted is a Checker whose answer the test sets, counting calls.
type scripted struct {
	mu     sync.Mutex
	calls  int
	status int
	err    error
}

func (s *scripted) check(context.Context, string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.status, s.err
}

func (s *scripted) set(status int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.err = status, err
}

func (s *scripted) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newCache(s *scripted) (*Cache, *clock) {
	clk := &clock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	c := New(s.check, 30*time.Second)
	c.now = clk.now
	return c, clk
}

const vault = "http://pi5.local:8123/"

func TestLookupIsNonBlockingThenFilledIn(t *testing.T) {
	s := &scripted{status: 200}
	c, _ := newCache(s)
	if got := c.Lookup(vault); got != Unknown {
		t.Fatalf("first lookup = %q; nothing can be known before the check", got)
	}
	c.Wait()
	if got := c.Lookup(vault); got != Up {
		t.Errorf("after the check = %q", got)
	}
	if got := c.Lookup("http://other.local/"); got != Unknown {
		t.Errorf("another app = %q; states are per address", got)
	}
	c.Wait()
}

func TestAnAnswerIsTrustedForTheTTLThenReplaced(t *testing.T) {
	s := &scripted{status: 200}
	c, clk := newCache(s)
	c.Lookup(vault)
	c.Wait()
	clk.t = clk.t.Add(29 * time.Second)
	c.Lookup(vault)
	c.Wait()
	if s.count() != 1 {
		t.Fatalf("checked %d times inside the ttl", s.count())
	}

	s.set(0, errors.New("connection refused"))
	clk.t = clk.t.Add(time.Second)
	if got := c.Lookup(vault); got != Up {
		t.Errorf("a stale answer = %q; it is given until the new one is in", got)
	}
	c.Wait()
	if got := c.Lookup(vault); got != Down || s.count() != 2 {
		t.Errorf("after the app stopped = %q after %d checks", got, s.count())
	}

	s.set(200, nil)
	clk.t = clk.t.Add(30 * time.Second)
	c.Lookup(vault)
	c.Wait()
	if got := c.Lookup(vault); got != Up {
		t.Errorf("after the app came back = %q", got)
	}
}

func TestOneCheckAtATimePerApp(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	c := New(func(context.Context, string) (int, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return 200, nil
	}, time.Minute)
	for range 20 {
		c.Lookup(vault)
	}
	close(release)
	c.Wait()
	if calls != 1 {
		t.Errorf("%d checks for 20 lookups of one app", calls)
	}
}

func TestForgetDropsRemovedApps(t *testing.T) {
	s := &scripted{status: 200}
	c, _ := newCache(s)
	c.Lookup(vault)
	c.Lookup("http://gone.local/")
	c.Wait()
	c.Forget(map[string]bool{vault: true})
	if got := c.Lookup(vault); got != Up {
		t.Errorf("a kept app = %q", got)
	}
	if got := c.Lookup("http://gone.local/"); got != Unknown {
		t.Errorf("a forgotten app = %q; it starts over", got)
	}
	c.Wait()
}

func TestHTTPCheckFollowsRedirectsAndReportsTheEnd(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ui", http.StatusFound) })
	mux.HandleFunc("/ui", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<title>ok</title>")) })
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "who?", http.StatusUnauthorized) })
	mux.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "oops", http.StatusInternalServerError) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	selfSigned := httptest.NewTLSServer(mux)
	defer selfSigned.Close()
	stopped := httptest.NewServer(mux)
	stopped.Close()

	check := HTTPCheck(5 * time.Second)
	cases := []struct {
		url  string
		want string
	}{
		{srv.URL + "/", Up},
		{srv.URL + "/login", Up},
		{srv.URL + "/broken", Down},
		{srv.URL + "/nowhere", Down},
		{selfSigned.URL + "/", Up},
		{stopped.URL + "/", Down},
	}
	for _, c := range cases {
		if got := Judge(check(context.Background(), c.url)); got != c.want {
			t.Errorf("%s = %q, want %q", c.url, got, c.want)
		}
	}
	if status, err := check(context.Background(), srv.URL+"/"); status != 200 || err != nil {
		t.Errorf("a redirect to a page ends at %d, %v; want the page's 200", status, err)
	}
}
