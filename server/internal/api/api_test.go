package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay28/homeapps/server/internal/branding"
	"github.com/chinmay28/homeapps/server/internal/custom"
	"github.com/chinmay28/homeapps/server/internal/discover"
	"github.com/chinmay28/homeapps/server/internal/manifest"
)

// fakeScanner answers a scan with what it was given and records the host.
type fakeScanner struct {
	res   discover.Result
	err   error
	hosts []string
	block chan struct{} // when set, Scan waits here (or for its context)
}

func (f *fakeScanner) Scan(ctx context.Context, host string) (discover.Result, error) {
	f.hosts = append(f.hosts, host)
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return discover.Result{}, ctx.Err()
		}
	}
	return f.res, f.err
}

// fakeHealth answers from a table and records what it was told to keep.
type fakeHealth struct {
	states map[string]string
	kept   map[string]bool
}

func (f *fakeHealth) Lookup(u string) string {
	if s, ok := f.states[u]; ok {
		return s
	}
	return "unknown"
}
func (f *fakeHealth) Forget(keep map[string]bool) { f.kept = keep }

// testHealth is the health every test server reads; a test fills it in.
var testHealth = &fakeHealth{}

func newTestServer(t *testing.T, scanner *fakeScanner) (*Server, *branding.Cache, http.Handler) {
	t.Helper()
	brands := branding.New(func(context.Context, string) (manifest.Brand, error) {
		return manifest.Brand{ThemeColor: "#e7d3a8", Icon: []byte("<svg></svg>"), IconType: "image/svg+xml"}, nil
	}, time.Hour, time.Minute)
	apps, err := custom.Open(filepath.Join(t.TempDir(), "custom-apps.json"))
	if err != nil {
		t.Fatal(err)
	}
	fetchImage := func(_ context.Context, u string) ([]byte, string, error) {
		if u == "http://img.local/logo.png" {
			return pngBytes, "image/png", nil
		}
		return nil, "", errors.New("connection refused")
	}
	*testHealth = fakeHealth{states: map[string]string{}}
	s := New(apps, brands, testHealth, fetchImage, scanner, "v2026.10.1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	s.Routes(mux)
	return s, brands, mux
}

func do(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// send makes a request with a JSON body ("" for none).
func send(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	return v
}

func TestCustomAppsLifecycle(t *testing.T) {
	_, brands, h := newTestServer(t, &fakeScanner{})
	if w := do(h, "/api/custom-apps"); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"apps":[]}` {
		t.Fatalf("empty list must be an explicit []: %d %s", w.Code, w.Body)
	}

	w := send(h, http.MethodPost, "/api/custom-apps", `{"name":"Router","url":"http://192.168.1.1"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	added := decode(t, w)
	id, _ := added["id"].(string)
	if !strings.HasPrefix(id, custom.IDPrefix) || added["url"] != "http://192.168.1.1/" {
		t.Errorf("added %v", added)
	}
	if v, ok := added["icon"]; !ok || v != "" {
		t.Errorf("icon must be present, and empty until the manifest is fetched: %v", added)
	}

	brands.Wait()
	list := decode(t, do(h, "/api/custom-apps"))["apps"].([]any)
	app := list[0].(map[string]any)
	want := map[string]any{"id": id, "name": "Router", "url": "http://192.168.1.1/", "color": "#e7d3a8",
		"icon": "/api/icons/" + branding.Key("http://192.168.1.1/"), "custom_icon": false}
	for k, v := range want {
		if app[k] != v {
			t.Errorf("app[%q] = %v, want %v", k, app[k], v)
		}
	}

	if w := send(h, http.MethodPut, "/api/custom-apps/"+id, `{"name":"Gateway","url":"https://192.168.1.1"}`); w.Code != http.StatusOK || decode(t, w)["name"] != "Gateway" {
		t.Errorf("update: %d %s", w.Code, w.Body)
	}
	if w := send(h, http.MethodDelete, "/api/custom-apps/"+id, ""); w.Code != http.StatusNoContent {
		t.Errorf("remove: %d %s", w.Code, w.Body)
	}
	if n := len(decode(t, do(h, "/api/custom-apps"))["apps"].([]any)); n != 0 {
		t.Errorf("%d apps left after remove", n)
	}
}

// pngBytes is a minimal image that sniffs as PNG.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 24)...)

func TestCustomAppIcons(t *testing.T) {
	_, brands, h := newTestServer(t, &fakeScanner{})
	id := decode(t, send(h, http.MethodPost, "/api/custom-apps", `{"name":"Router","url":"http://192.168.1.1"}`))["id"].(string)
	brands.Wait()
	iconPath := "/api/custom-apps/" + id + "/icon"
	if w := do(h, iconPath); w.Code != http.StatusNotFound {
		t.Errorf("an app with no icon of its own has none to serve: %d", w.Code)
	}

	// Uploaded: the picture itself, base64 in JSON.
	body, _ := json.Marshal(map[string]any{"data": pngBytes})
	w := send(h, http.MethodPut, iconPath, string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	app := decode(t, w)
	icon, _ := app["icon"].(string)
	if !strings.HasPrefix(icon, iconPath+"?v=") || app["custom_icon"] != true || app["color"] != "#e7d3a8" {
		t.Errorf("after upload: %v; want a versioned icon URL, custom_icon, the manifest's colour", app)
	}
	served := do(h, icon)
	if served.Code != http.StatusOK || served.Header().Get("Content-Type") != "image/png" || served.Body.String() != string(pngBytes) {
		t.Errorf("serving the upload: %d %q", served.Code, served.Header().Get("Content-Type"))
	}
	if !strings.Contains(served.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("an uploaded icon is served from our origin; it must be sandboxed")
	}
	if w := send(h, http.MethodPut, "/api/custom-apps/"+id, `{"name":"Gateway","url":"http://192.168.1.1"}`); decode(t, w)["custom_icon"] != true {
		t.Errorf("renaming must keep the icon: %s", w.Body)
	}

	// By address: fetched once and kept, so it needn't stay reachable.
	w = send(h, http.MethodPut, iconPath, `{"url":"http://img.local/logo.png"}`)
	if w.Code != http.StatusOK || decode(t, w)["icon"] != icon {
		t.Errorf("by address: %d %s; the same picture keeps the same URL", w.Code, w.Body)
	}

	// Cleared: back to the manifest's icon.
	w = send(h, http.MethodDelete, iconPath, "")
	if app := decode(t, w); w.Code != http.StatusOK || app["custom_icon"] != false || app["icon"] != "/api/icons/"+branding.Key("http://192.168.1.1/") {
		t.Errorf("clear: %d %v", w.Code, app)
	}
	if do(h, iconPath).Code != http.StatusNotFound {
		t.Error("a cleared icon is still served")
	}
}

func TestCustomAppIconErrors(t *testing.T) {
	_, _, h := newTestServer(t, &fakeScanner{})
	id := decode(t, send(h, http.MethodPost, "/api/custom-apps", `{"name":"A","url":"http://a/"}`))["id"].(string)
	iconPath := "/api/custom-apps/" + id + "/icon"
	notImage, _ := json.Marshal(map[string]any{"data": []byte("<html>")})
	png, _ := json.Marshal(map[string]any{"data": pngBytes})

	formPut := httptest.NewRequest(http.MethodPut, iconPath, strings.NewReader("url=http://img.local/logo.png"))
	formPut.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	formW := httptest.NewRecorder()
	h.ServeHTTP(formW, formPut)

	cases := []struct {
		name string
		w    *httptest.ResponseRecorder
		code int
		says string
	}{
		{"form put", formW, http.StatusUnsupportedMediaType, "application/json"},
		{"neither", send(h, http.MethodPut, iconPath, `{}`), http.StatusBadRequest, "either"},
		{"both", send(h, http.MethodPut, iconPath, `{"url":"http://img.local/logo.png","data":"AAAA"}`), http.StatusBadRequest, "either"},
		{"not base64", send(h, http.MethodPut, iconPath, `{"data":"%%%"}`), http.StatusBadRequest, "body"},
		{"not an image", send(h, http.MethodPut, iconPath, string(notImage)), http.StatusBadRequest, "not a picture"},
		{"bad address", send(h, http.MethodPut, iconPath, `{"url":"javascript:alert(1)"}`), http.StatusBadRequest, "http://"},
		{"unreachable", send(h, http.MethodPut, iconPath, `{"url":"http://gone.local/x.png"}`), http.StatusBadRequest, "could not load"},
		{"unknown app", send(h, http.MethodPut, "/api/custom-apps/ca-nope/icon", string(png)), http.StatusNotFound, "no such app"},
		{"clear unknown", send(h, http.MethodDelete, "/api/custom-apps/ca-nope/icon", ""), http.StatusNotFound, "no such app"},
		{"get unknown", do(h, "/api/custom-apps/ca-nope/icon"), http.StatusNotFound, "no such icon"},
	}
	for _, c := range cases {
		if c.w.Code != c.code || !strings.Contains(decode(t, c.w)["error"].(string), c.says) {
			t.Errorf("%s: %d %s; want %d mentioning %q", c.name, c.w.Code, c.w.Body, c.code, c.says)
		}
	}
}

func TestCustomAppsErrors(t *testing.T) {
	_, _, h := newTestServer(t, &fakeScanner{})
	send(h, http.MethodPost, "/api/custom-apps", `{"name":"A","url":"http://a/"}`)

	formPost := httptest.NewRequest(http.MethodPost, "/api/custom-apps", strings.NewReader("name=x&url=http://evil/"))
	formPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	formW := httptest.NewRecorder()
	h.ServeHTTP(formW, formPost)

	cases := []struct {
		name string
		w    *httptest.ResponseRecorder
		code int
		says string
	}{
		{"form post (a cross-site page can send one)", formW, http.StatusUnsupportedMediaType, "application/json"},
		{"bad json", send(h, http.MethodPost, "/api/custom-apps", `{`), http.StatusBadRequest, "body"},
		{"bad scheme", send(h, http.MethodPost, "/api/custom-apps", `{"url":"javascript:alert(1)"}`), http.StatusBadRequest, "http://"},
		{"duplicate", send(h, http.MethodPost, "/api/custom-apps", `{"url":"http://a"}`), http.StatusConflict, "already exists"},
		{"update unknown", send(h, http.MethodPut, "/api/custom-apps/ca-nope", `{"url":"http://b/"}`), http.StatusNotFound, "no such app"},
		{"remove unknown", send(h, http.MethodDelete, "/api/custom-apps/ca-nope", ""), http.StatusNotFound, "no such app"},
	}
	for _, c := range cases {
		if c.w.Code != c.code || !strings.Contains(decode(t, c.w)["error"].(string), c.says) {
			t.Errorf("%s: %d %s; want %d mentioning %q", c.name, c.w.Code, c.w.Body, c.code, c.says)
		}
	}
}

func TestDiscoverPinsTheWireShape(t *testing.T) {
	scanner := &fakeScanner{res: discover.Result{Host: "pi5.local", Open: 5, Apps: []discover.App{
		{Name: "SAND Vault", URL: "http://pi5.local:8123/", Port: 8123},
		{Name: "HomeApps", URL: "http://pi5.local:8686/", Port: 8686},
		{Name: "Thought Mesh", URL: "http://pi5.local:8881/", Port: 8881},
	}}}
	_, _, h := newTestServer(t, scanner)
	if w := send(h, http.MethodPost, "/api/custom-apps", `{"name":"Mesh","url":"http://pi5.local:8881"}`); w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}

	r := httptest.NewRequest(http.MethodPost, "/api/discover", strings.NewReader(`{"host":" Pi5.local "}`))
	r.Header.Set("Content-Type", "application/json")
	r.Host = "pi5.local:8686" // how the phone reached the launcher
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("discover: %d %s", w.Code, w.Body)
	}
	if len(scanner.hosts) != 1 || scanner.hosts[0] != " Pi5.local " {
		t.Errorf("the scanner cleans the host itself; it was given %q", scanner.hosts)
	}
	var body struct {
		Host      string           `json:"host"`
		OpenPorts int              `json:"open_ports"`
		Apps      []map[string]any `json:"apps"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Host != "pi5.local" || body.OpenPorts != 5 || len(body.Apps) != 2 {
		t.Fatalf("body = %s; the launcher itself must not be offered", w.Body)
	}
	want := []map[string]any{
		{"name": "SAND Vault", "url": "http://pi5.local:8123/", "port": float64(8123), "added": false},
		{"name": "Thought Mesh", "url": "http://pi5.local:8881/", "port": float64(8881), "added": true},
	}
	for i, wantApp := range want {
		for k, v := range wantApp {
			if body.Apps[i][k] != v {
				t.Errorf("apps[%d][%q] = %v, want %v", i, k, body.Apps[i][k], v)
			}
		}
	}
	// Discovery only reports: nothing was added by it.
	if apps := decode(t, do(h, "/api/custom-apps"))["apps"].([]any); len(apps) != 1 {
		t.Errorf("a scan added apps by itself: %v", apps)
	}

	_, _, h = newTestServer(t, &fakeScanner{res: discover.Result{Host: "nas.local"}})
	if w := send(h, http.MethodPost, "/api/discover", `{"host":"nas.local"}`); !strings.Contains(w.Body.String(), `"apps":[]`) {
		t.Errorf("nothing found must be an explicit []: %s", w.Body)
	}
}

func TestDiscoverErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
		says string
	}{
		{fmt.Errorf("%w: a host name or address is required", discover.ErrInvalid), http.StatusBadRequest, "is required"},
		{fmt.Errorf("%w: example.com is 93.184.216.34", discover.ErrNotLocal), http.StatusBadRequest, "home network"},
		{fmt.Errorf("%w: nowhere.lan", discover.ErrUnresolved), http.StatusBadRequest, "cannot find"},
		{context.DeadlineExceeded, http.StatusGatewayTimeout, "too long"},
		{context.Canceled, http.StatusServiceUnavailable, "stopped"},
	}
	for _, c := range cases {
		_, _, h := newTestServer(t, &fakeScanner{err: c.err})
		w := send(h, http.MethodPost, "/api/discover", `{"host":"x"}`)
		if w.Code != c.code || !strings.Contains(decode(t, w)["error"].(string), c.says) {
			t.Errorf("%v -> %d %s; want %d mentioning %q", c.err, w.Code, w.Body, c.code, c.says)
		}
	}

	scanner := &fakeScanner{}
	_, _, h := newTestServer(t, scanner)
	// A form post is what another site's page could send through a visitor.
	r := httptest.NewRequest(http.MethodPost, "/api/discover", strings.NewReader("host=192.168.1.1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnsupportedMediaType || len(scanner.hosts) != 0 {
		t.Errorf("a form post started a scan: %d, scanned %v", w.Code, scanner.hosts)
	}
	if w := send(h, http.MethodPost, "/api/discover", `{`); w.Code != http.StatusBadRequest {
		t.Errorf("bad JSON: %d", w.Code)
	}
	if w := do(h, "/api/discover"); w.Code != http.StatusNotFound {
		t.Errorf("GET /api/discover: %d; a scan is never started by a link", w.Code)
	}
}

func TestDiscoverRunsOneScanAtATimeAndGivesUp(t *testing.T) {
	scanner := &fakeScanner{block: make(chan struct{})}
	s, _, h := newTestServer(t, scanner)
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- send(h, http.MethodPost, "/api/discover", `{"host":"a"}`) }()
	for !func() bool { // wait until the first scan holds the lock
		if s.scanning.TryLock() {
			s.scanning.Unlock()
			return false
		}
		return true
	}() {
		time.Sleep(time.Millisecond)
	}
	if w := send(h, http.MethodPost, "/api/discover", `{"host":"b"}`); w.Code != http.StatusConflict {
		t.Errorf("a second scan while one runs: %d %s", w.Code, w.Body)
	}
	close(scanner.block)
	if w := <-first; w.Code != http.StatusOK {
		t.Errorf("the first scan: %d %s", w.Code, w.Body)
	}

	scanner.block = make(chan struct{}) // never closed: only the timeout ends it
	s.scanTimeout = 10 * time.Millisecond
	if w := send(h, http.MethodPost, "/api/discover", `{"host":"c"}`); w.Code != http.StatusGatewayTimeout {
		t.Errorf("a scan past its time limit: %d %s", w.Code, w.Body)
	}
}

func TestIsSelf(t *testing.T) {
	cases := []struct {
		requestHost, host string
		port              int
		want              bool
	}{
		{"pi5.local:8686", "pi5.local", 8686, true},
		{"PI5.local:8686", "pi5.local", 8686, true},
		{"pi5.local:8686", "pi5.local", 8123, false},
		{"pi5.local:8686", "nas.local", 8686, false},
		{"pi5.local", "pi5.local", 80, true},
		{"[fd00::1]:8686", "fd00::1", 8686, true},
		{"192.168.1.5:8686", "192.168.1.5", 8686, true},
	}
	for _, c := range cases {
		if got := isSelf(c.requestHost, c.host, c.port); got != c.want {
			t.Errorf("isSelf(%q, %q, %d) = %v, want %v", c.requestHost, c.host, c.port, got, c.want)
		}
	}
}

func TestAppsCarryTheirHealth(t *testing.T) {
	_, _, h := newTestServer(t, &fakeScanner{})
	for _, body := range []string{
		`{"name":"Vault","url":"http://pi5.local:8123/"}`,
		`{"name":"Mesh","url":"http://pi5.local:8881/"}`,
		`{"name":"New","url":"http://pi5.local:9000/"}`,
	} {
		if w := send(h, http.MethodPost, "/api/custom-apps", body); w.Code != http.StatusCreated || decode(t, w)["health"] != "unknown" {
			t.Fatalf("add: %d %s; a new app is unknown until it has been checked", w.Code, w.Body)
		}
	}
	testHealth.states["http://pi5.local:8123/"] = "up"
	testHealth.states["http://pi5.local:8881/"] = "down"
	got := map[string]any{}
	for _, a := range decode(t, do(h, "/api/custom-apps"))["apps"].([]any) {
		app := a.(map[string]any)
		got[app["name"].(string)] = app["health"]
	}
	want := map[string]any{"Vault": "up", "Mesh": "down", "New": "unknown"}
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s: health %v, want %v", name, got[name], state)
		}
	}
	// Listing tells the checker which addresses are still worth remembering.
	if len(testHealth.kept) != 3 || !testHealth.kept["http://pi5.local:8881/"] {
		t.Errorf("kept = %v, want the three listed addresses", testHealth.kept)
	}
}

func TestIconHeaders(t *testing.T) {
	_, brands, h := newTestServer(t, &fakeScanner{})
	if w := send(h, http.MethodPost, "/api/custom-apps", `{"name":"SAND Vault","url":"http://pi5:8123/"}`); w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	do(h, "/api/custom-apps") // schedules the branding fetch
	brands.Wait()
	w := do(h, "/api/icons/"+branding.Key("http://pi5:8123/"))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("icon: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("an SVG from another app is served from our origin; it must be sandboxed")
	}
	if do(h, "/api/icons/unknown").Code != http.StatusNotFound {
		t.Error("unknown icon key should 404")
	}
}

func TestHealthAndUnknownRoutes(t *testing.T) {
	_, _, h := newTestServer(t, &fakeScanner{})
	w := do(h, "/api/health")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"version":"v2026.10.1"`) {
		t.Errorf("health: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"app":"homeapps"`) {
		t.Errorf("health must name the app so the shell can tell it from a sibling app: %s", w.Body)
	}
	if w := do(h, "/api/nope"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"error"`) {
		t.Errorf("unknown API path: %d %s", w.Code, w.Body)
	}
}
