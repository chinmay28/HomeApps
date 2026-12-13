package discover

import (
	"cmp"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
)

// App is one thing found on a host: an address that answers like a web app.
type App struct {
	Name string // the page's title, else "host:port"
	URL  string // what to open: the root of that port
	Port int
}

// Result is what one scan of a host found.
type Result struct {
	Host string // the cleaned host the apps' URLs are built on
	Open int    // how many ports accepted a connection
	Apps []App  // by port; never nil
}

// Scanner scans one host at a time. Build it with New; it is safe for
// concurrent use, though each Scan opens Workers connections at once.
type Scanner struct {
	// Workers is how many ports are tried at once. A closed port on a LAN
	// answers at once, so most of a scan is spent waiting on the ports a
	// firewall drops silently: 65535 / Workers × DialTimeout at worst.
	Workers int
	// DialTimeout is how long a port gets to accept a connection.
	DialTimeout time.Duration
	// ProbeTimeout is how long an open port gets to answer a page.
	ProbeTimeout time.Duration
	// MaxOpen bounds the ports probed over HTTP: a host that accepts on
	// every port (a tarpit, some proxies) must not turn into 65535 requests.
	MaxOpen int

	ports   []int // nil means every port, 1 to 65535; tests narrow it
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
}

// New returns a scanner with defaults sized for a Raspberry Pi on a LAN: a
// host that drops every packet is given up on in about a minute.
func New() *Scanner {
	return &Scanner{
		Workers:      512,
		DialTimeout:  500 * time.Millisecond,
		ProbeTimeout: 4 * time.Second,
		MaxOpen:      256,
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
	}
}

// Scan cleans rawHost (CleanHost), refuses a host that is not on the home
// network (Private), then tries every TCP port and asks each open one for a
// page. The errors are ErrInvalid, ErrUnresolved, ErrNotLocal, or ctx's when
// it ends first.
//
// The address is resolved once and that address is what gets dialled, so a
// name cannot pass the check and then point somewhere else.
func (s *Scanner) Scan(ctx context.Context, rawHost string) (Result, error) {
	host, err := CleanHost(rawHost)
	if err != nil {
		return Result{}, err
	}
	ip, err := s.address(ctx, host)
	if err != nil {
		return Result{}, err
	}
	open := s.openPorts(ctx, ip)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	res := Result{Host: host, Open: len(open), Apps: []App{}}
	if len(open) > s.MaxOpen {
		open = open[:s.MaxOpen]
	}

	client := s.client(host, ip)
	defer client.CloseIdleConnections()
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, 8)
	)
	for _, port := range open {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if app, ok := probe(ctx, client, host, port); ok {
				mu.Lock()
				res.Apps = append(res.Apps, app)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	slices.SortFunc(res.Apps, func(a, b App) int { return cmp.Compare(a.Port, b.Port) })
	return res, nil
}

func (s *Scanner) address(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return pick(host, []netip.Addr{ip})
	}
	ips, err := s.resolve(ctx, host)
	if err != nil {
		if ctx.Err() != nil {
			return netip.Addr{}, ctx.Err()
		}
		return pick(host, nil) // ErrUnresolved, whatever the resolver said
	}
	return pick(host, ips)
}

// openPorts returns, in order, the ports of ip that accept a TCP connection.
func (s *Scanner) openPorts(ctx context.Context, ip netip.Addr) []int {
	next := make(chan int)
	go func() {
		defer close(next)
		send := func(p int) bool {
			select {
			case next <- p:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if s.ports != nil {
			for _, p := range s.ports {
				if !send(p) {
					return
				}
			}
			return
		}
		for p := 1; p <= 65535; p++ {
			if !send(p) {
				return
			}
		}
	}()

	dialer := net.Dialer{Timeout: s.DialTimeout}
	var (
		mu   sync.Mutex
		open []int
		wg   sync.WaitGroup
	)
	for range max(s.Workers, 1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range next {
				conn, err := dialer.DialContext(ctx, "tcp", netip.AddrPortFrom(ip, uint16(p)).String())
				if err != nil {
					continue
				}
				// Reset rather than linger: thousands of half-closed sockets
				// are no use to either end.
				if tcp, ok := conn.(*net.TCPConn); ok {
					_ = tcp.SetLinger(0)
				}
				conn.Close()
				mu.Lock()
				open = append(open, p)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	slices.Sort(open)
	return open
}

// client asks host's ports for pages, always at ip. A redirect is followed
// only while it stays on host, so every request it makes goes to the address
// that was checked. Certificates are not verified: home apps sign their own,
// and all this learns is whether a page is there.
func (s *Scanner) client(host string, ip netip.Addr) *http.Client {
	dialer := net.Dialer{Timeout: s.ProbeTimeout}
	return &http.Client{
		Timeout: s.ProbeTimeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
			},
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Hostname() != host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// maxProbe is how much of a page is read to find its title.
const maxProbe = 64 << 10

// probe asks one open port for its front page, over http and then https, and
// reports the app there if Classify says it is one. A port that only sends
// the browser to another port of the same host is not an app: that port is
// found on its own.
func probe(ctx context.Context, client *http.Client, host string, port int) (App, bool) {
	for _, scheme := range []string{"http", "https"} {
		root := rootURL(scheme, host, port)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, root, nil)
		if err != nil {
			return App{}, false
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HomeApps; +https://github.com/chinmay28/homeapps)")
		req.Header.Set("Accept", "text/html,*/*;q=0.5")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxProbe))
		resp.Body.Close()
		// A TLS port answers plain HTTP with a 400; let https have its turn.
		if scheme == "http" && resp.StatusCode == http.StatusBadRequest {
			continue
		}
		if portOf(resp.Request.URL) != port {
			return App{}, false
		}
		name, ok := Classify(resp.StatusCode, resp.Header.Get("Content-Type"), body)
		if !ok {
			return App{}, false
		}
		if name == "" {
			name = net.JoinHostPort(host, strconv.Itoa(port))
		}
		return App{Name: name, URL: root, Port: port}, true
	}
	return App{}, false
}

// rootURL is the address of a port's front page, without the port when it is
// the scheme's own, the way a person would type it.
func rootURL(scheme, host string, port int) string {
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: "/"}
	if scheme == "http" && port == 80 || scheme == "https" && port == 443 {
		u.Host = host
		if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
			u.Host = "[" + host + "]"
		}
	}
	return u.String()
}

func portOf(u *url.URL) int {
	if p, err := strconv.Atoi(u.Port()); err == nil {
		return p
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}
