package discover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCleanHost(t *testing.T) {
	good := map[string]string{
		"pi5.local":                 "pi5.local",
		"  Pi5.Local.  ":            "pi5.local",
		"http://pi5.local:8080/x?y": "pi5.local",
		"pi5.local:8080":            "pi5.local",
		"192.168.1.10":              "192.168.1.10",
		"192.168.1.10:8686/":        "192.168.1.10",
		"https://192.168.1.10":      "192.168.1.10",
		"[fd00::1]:8080":            "fd00::1",
		"fd00::1":                   "fd00::1",
		"::ffff:192.168.1.10":       "192.168.1.10",
		"my_nas":                    "my_nas",
		"localhost":                 "localhost",
	}
	for in, want := range good {
		if got, err := CleanHost(in); err != nil || got != want {
			t.Errorf("CleanHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", "http://", "a b", "pi5..local", "user@pi5.local", "fe80::1%eth0", "pi5.local;rm", strings.Repeat("a", 64) + ".local", "exa$mple"} {
		if got, err := CleanHost(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("CleanHost(%q) = %q, %v; want ErrInvalid", in, got, err)
		}
	}
}

func TestPrivate(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":          true,
		"10.1.2.3":           true,
		"172.16.0.1":         true,
		"172.32.0.1":         false,
		"192.168.1.1":        true,
		"169.254.10.10":      true,
		"100.64.0.1":         true, // a tailnet
		"100.127.255.254":    true,
		"100.128.0.1":        false,
		"8.8.8.8":            false,
		"0.0.0.0":            false,
		"::1":                true,
		"fd12:3456::1":       true,
		"fe80::1":            true,
		"2606:4700::1111":    false,
		"::ffff:192.168.1.1": true,
		"::ffff:8.8.8.8":     false,
	}
	for in, want := range cases {
		if got := Private(netip.MustParseAddr(in)); got != want {
			t.Errorf("Private(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestPickPrefersIPv4AndRefusesAnythingPublic(t *testing.T) {
	addrs := func(s ...string) []netip.Addr {
		out := []netip.Addr{}
		for _, a := range s {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	if ip, err := pick("h", addrs("fd00::1", "192.168.1.5", "10.0.0.5")); err != nil || ip.String() != "192.168.1.5" {
		t.Errorf("pick = %v, %v", ip, err)
	}
	if ip, err := pick("h", addrs("fd00::1")); err != nil || ip.String() != "fd00::1" {
		t.Errorf("pick = %v, %v", ip, err)
	}
	if _, err := pick("h", addrs("192.168.1.5", "8.8.8.8")); !errors.Is(err, ErrNotLocal) {
		t.Errorf("a name that also points outside: %v", err)
	}
	if _, err := pick("h", nil); !errors.Is(err, ErrUnresolved) {
		t.Errorf("no addresses: %v", err)
	}
}

func TestClassify(t *testing.T) {
	page := []byte("<!doctype html><html><head><title> SAND   Vault\n</title></head></html>")
	cases := []struct {
		name        string
		status      int
		contentType string
		body        []byte
		wantName    string
		wantOK      bool
	}{
		{"a page", 200, "text/html; charset=utf-8", page, "SAND Vault", true},
		{"a page without a title", 200, "text/html", []byte("<html><body>hi</body></html>"), "", true},
		{"xhtml", 200, "application/xhtml+xml", page, "SAND Vault", true},
		{"no declared type, sniffed", 200, "", page, "SAND Vault", true},
		{"a JSON API", 200, "application/json", []byte(`{"status":"ok"}`), "", false},
		{"metrics", 200, "text/plain; version=0.0.4", []byte("go_goroutines 7\n"), "", false},
		{"JSON that mentions a title", 200, "application/json", []byte(`"<title>x</title>"`), "", false},
		{"a login wall", 401, "text/html", []byte("<title>Router</title>"), "Router", true},
		{"a bare 401", 401, "", nil, "", true},
		{"forbidden", 403, "text/plain", []byte("no"), "", true},
		{"a redirect off the host", 302, "", nil, "", true},
		{"not found", 404, "text/html", page, "", false},
		{"bad request", 400, "text/html", page, "", false},
		{"server error", 502, "text/html", page, "", false},
	}
	for _, c := range cases {
		name, ok := Classify(c.status, c.contentType, c.body)
		if name != c.wantName || ok != c.wantOK {
			t.Errorf("%s: Classify = %q, %v; want %q, %v", c.name, name, ok, c.wantName, c.wantOK)
		}
	}
}

func TestTitle(t *testing.T) {
	cases := map[string]string{
		"<title>Home</title>":                             "Home",
		"<TITLE lang=en>Tom &amp; Jerry&#39;s</TITLE>":    "Tom & Jerry's",
		"<title>\n  two\tlines\r\n here </title>":         "two lines here",
		"<title></title>":                                 "",
		"<p>no title</p>":                                 "",
		"<title>a\x00b</title>":                           "a b",
		"<title>" + strings.Repeat("é", 100) + "</title>": strings.Repeat("é", MaxName),
		"<title>one</title><title>two</title>":            "one",
	}
	for in, want := range cases {
		if got := Title([]byte(in)); got != want {
			t.Errorf("Title(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRootURL(t *testing.T) {
	cases := []struct {
		scheme, host string
		port         int
		want         string
	}{
		{"http", "pi5.local", 8123, "http://pi5.local:8123/"},
		{"http", "pi5.local", 80, "http://pi5.local/"},
		{"https", "pi5.local", 443, "https://pi5.local/"},
		{"https", "pi5.local", 80, "https://pi5.local:80/"},
		{"http", "fd00::1", 8080, "http://[fd00::1]:8080/"},
		{"http", "fd00::1", 80, "http://[fd00::1]/"},
	}
	for _, c := range cases {
		if got := rootURL(c.scheme, c.host, c.port); got != c.want {
			t.Errorf("rootURL(%s, %s, %d) = %q, want %q", c.scheme, c.host, c.port, got, c.want)
		}
	}
}

// portOfServer is the port an httptest server listens on.
func portOfServer(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(u.Port())
	return p
}

func page(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, body)
	}
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestScanFindsTheAppsAndOnlyTheApps(t *testing.T) {
	start := func(h http.Handler) int {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return portOfServer(t, srv)
	}
	app := start(page("<title>Thought Mesh</title>"))
	untitled := start(page("<p>hello</p>"))
	api := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	login := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="router"`)
		http.Error(w, "sign in", http.StatusUnauthorized)
	}))
	// Sends the browser to another port of the same host: not an app itself.
	redirector := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:"+strconv.Itoa(app)+"/", http.StatusFound)
	}))
	// Sends the browser to its own /ui: an app, at its root.
	deep := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ui" {
			http.Redirect(w, r, "/ui", http.StatusFound)
			return
		}
		page("<title>Deep</title>")(w, r)
	}))
	// Sends the browser to sign in on another host. It must not be followed.
	sso := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://sso.invalid/login", http.StatusFound)
	}))
	tlsSrv := httptest.NewTLSServer(page("<title>Secure NAS</title>"))
	t.Cleanup(tlsSrv.Close)
	secure := portOfServer(t, tlsSrv)
	// Accepts and says nothing a browser understands, like a database.
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	go func() {
		for {
			c, err := raw.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("\x00\x01nope\r\n"))
			c.Close()
		}
	}()
	rawPort := raw.Addr().(*net.TCPAddr).Port
	closed := closedPort(t)

	s := New()
	s.ports = []int{app, untitled, api, login, redirector, deep, sso, secure, rawPort, closed}
	res, err := s.Scan(context.Background(), "http://127.0.0.1:9/whatever")
	if err != nil {
		t.Fatal(err)
	}
	if res.Host != "127.0.0.1" || res.Open != 9 {
		t.Errorf("host %q, %d open; want 127.0.0.1 and 9 (all but the closed port)", res.Host, res.Open)
	}
	got := map[int]App{}
	last := 0
	for _, a := range res.Apps {
		got[a.Port] = a
		if a.Port < last {
			t.Errorf("apps are not in port order: %v", res.Apps)
		}
		last = a.Port
	}
	want := map[int]App{
		app:      {Name: "Thought Mesh", URL: fmt.Sprintf("http://127.0.0.1:%d/", app)},
		untitled: {Name: fmt.Sprintf("127.0.0.1:%d", untitled), URL: fmt.Sprintf("http://127.0.0.1:%d/", untitled)},
		login:    {Name: fmt.Sprintf("127.0.0.1:%d", login), URL: fmt.Sprintf("http://127.0.0.1:%d/", login)},
		deep:     {Name: "Deep", URL: fmt.Sprintf("http://127.0.0.1:%d/", deep)},
		sso:      {Name: fmt.Sprintf("127.0.0.1:%d", sso), URL: fmt.Sprintf("http://127.0.0.1:%d/", sso)},
		secure:   {Name: "Secure NAS", URL: fmt.Sprintf("https://127.0.0.1:%d/", secure)},
	}
	for port, w := range want {
		w.Port = port
		if got[port] != w {
			t.Errorf("port %d: got %+v, want %+v", port, got[port], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("found %d apps, want %d: %+v", len(got), len(want), res.Apps)
	}
}

func TestScanDialsTheAddressItChecked(t *testing.T) {
	srv := httptest.NewServer(page("<title>NAS</title>"))
	defer srv.Close()
	s := New()
	s.ports = []int{portOfServer(t, srv)}
	s.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "nas.local" {
			t.Errorf("resolved %q", host)
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	res, err := s.Scan(context.Background(), "NAS.local")
	if err != nil || len(res.Apps) != 1 {
		t.Fatalf("scan = %+v, %v", res, err)
	}
	// The URL carries the name that was typed; the request went to the address.
	if want := fmt.Sprintf("http://nas.local:%d/", s.ports[0]); res.Apps[0].URL != want || res.Apps[0].Name != "NAS" {
		t.Errorf("app = %+v, want URL %s", res.Apps[0], want)
	}
}

func TestScanRefusals(t *testing.T) {
	s := New()
	s.ports = []int{}
	s.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "both.example":
			return []netip.Addr{netip.MustParseAddr("192.168.1.2"), netip.MustParseAddr("93.184.216.34")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	cases := map[string]error{
		"":             ErrInvalid,
		"not a host":   ErrInvalid,
		"8.8.8.8":      ErrNotLocal,
		"example.com":  ErrNotLocal,
		"both.example": ErrNotLocal,
		"nowhere.lan":  ErrUnresolved,
	}
	for host, want := range cases {
		if _, err := s.Scan(context.Background(), host); !errors.Is(err, want) {
			t.Errorf("Scan(%q): %v, want %v", host, err, want)
		}
	}
}

func TestScanCoversEveryPortByDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("dials all 65535 loopback ports")
	}
	srv := httptest.NewServer(page("<title>Found</title>"))
	defer srv.Close()
	port := portOfServer(t, srv)
	res, err := New().Scan(context.Background(), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Apps {
		if a.Port == port && a.Name == "Found" {
			return
		}
	}
	t.Errorf("a full scan missed the app on port %d: %+v", port, res.Apps)
}

func TestScanStopsWhenTheContextEnds(t *testing.T) {
	s := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, err := s.Scan(ctx, "127.0.0.1"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a cancelled scan took %s", d)
	}
}

func TestScanCapsTheProbes(t *testing.T) {
	a := httptest.NewServer(page("<title>A</title>"))
	defer a.Close()
	b := httptest.NewServer(page("<title>B</title>"))
	defer b.Close()
	s := New()
	s.MaxOpen = 1
	s.ports = []int{portOfServer(t, a), portOfServer(t, b)}
	res, err := s.Scan(context.Background(), "127.0.0.1")
	if err != nil || res.Open != 2 || len(res.Apps) != 1 {
		t.Errorf("res = %+v, %v; want 2 open and 1 probed", res, err)
	}
}
