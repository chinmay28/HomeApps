// Package health says whether each app on the launcher is answering, so a
// tile can carry a dot without anything being fetched on the request path.
//
// The check is one GET of the app's own address. Judge is the rule, pure and
// tested without a network; Cache remembers the last answer per address and
// refreshes it in the background, the way branding does for icons: Lookup
// never blocks, so the first poll after a start says "unknown" and the next
// one knows.
package health

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"sync"
	"time"
)

// A state, as the launcher draws it.
const (
	Up      = "up"
	Down    = "down"
	Unknown = "unknown" // not checked yet
)

// Judge turns one check's outcome into a state. status is where the request
// ended up after following redirects; err is set when no answer came at all.
//
// An app is up when it answers 200. So is one that answers by asking who is
// there (401, 403), or with a redirect that could not be followed further:
// a router's login wall is running, and a dot that is amber for ever would
// only teach people to ignore it. Anything else (no answer, 404, 5xx) is
// down. Pure.
func Judge(status int, err error) string {
	switch {
	case err != nil:
		return Down
	case status == http.StatusOK, status == http.StatusUnauthorized, status == http.StatusForbidden:
		return Up
	case status >= 300 && status < 400:
		return Up
	}
	return Down
}

// Checker asks one app for its page and reports the final status code:
// HTTPCheck with a client bound in.
type Checker func(ctx context.Context, appURL string) (status int, err error)

// HTTPCheck returns the Checker the server uses: a GET that follows
// redirects and reads nothing of the page. Certificates are not verified:
// home apps sign their own, and all this asks is whether something answers.
func HTTPCheck(timeout time.Duration) Checker {
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
			ResponseHeaderTimeout: timeout,
			MaxIdleConnsPerHost:   1,
			IdleConnTimeout:       90 * time.Second,
		},
	}
	return func(ctx context.Context, appURL string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, appURL, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HomeApps; +https://github.com/chinmay28/homeapps)")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		// A little of the body, so the connection can be reused next time.
		_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
		resp.Body.Close()
		return resp.StatusCode, nil
	}
}

type entry struct {
	state    string
	checked  time.Time
	inflight bool
}

// Cache is safe for concurrent use.
type Cache struct {
	check   Checker
	now     func() time.Time
	ttl     time.Duration // how long an answer is trusted
	timeout time.Duration
	slots   chan struct{} // bounds concurrent checks: a Pi, not a crawler

	mu      sync.Mutex
	entries map[string]*entry // by app URL
	wg      sync.WaitGroup
}

// New returns a cache that checks an app again once its answer is older than
// ttl. Nothing is checked unless someone is looking: checks start in Lookup.
func New(check Checker, ttl time.Duration) *Cache {
	return &Cache{
		check:   check,
		now:     time.Now,
		ttl:     ttl,
		timeout: 10 * time.Second,
		slots:   make(chan struct{}, 8),
		entries: map[string]*entry{},
	}
}

// Lookup reports the last known state of appURL (Unknown before its first
// check finishes) and schedules a check if that is missing or older than ttl.
// A stale answer is still given: it is replaced, not withdrawn.
func (c *Cache) Lookup(appURL string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[appURL]
	if e == nil {
		e = &entry{state: Unknown}
		c.entries[appURL] = e
	}
	if !e.inflight && (e.checked.IsZero() || c.now().Sub(e.checked) >= c.ttl) {
		e.inflight = true
		c.wg.Add(1)
		go c.refresh(appURL)
	}
	return e.state
}

func (c *Cache) refresh(appURL string) {
	defer c.wg.Done()
	c.slots <- struct{}{}
	defer func() { <-c.slots }()

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	state := Judge(c.check(ctx, appURL))

	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[appURL]
	e.inflight = false
	e.checked = c.now()
	e.state = state
}

// Forget drops what is known about every address not in keep, so the cache
// does not outgrow the apps list as apps are removed or moved.
func (c *Cache) Forget(keep map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for u, e := range c.entries {
		if !keep[u] && !e.inflight {
			delete(c.entries, u)
		}
	}
}

// Wait blocks until every check started so far has finished. For tests and
// orderly shutdown.
func (c *Cache) Wait() { c.wg.Wait() }
