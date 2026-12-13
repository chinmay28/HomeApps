// Package api is HomeApps' HTTP surface: the apps on the launcher, discovery
// of the apps a host is serving, each app's icon and whether it is answering,
// and its own health. Decoding and encoding only — the rules live in custom,
// discover, branding and health.
//
// The JSON is snake_case with explicit [] and null, the convention of the
// sibling apps; errors are {"error": "..."}.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chinmay28/homeapps/server/internal/branding"
	"github.com/chinmay28/homeapps/server/internal/custom"
	"github.com/chinmay28/homeapps/server/internal/discover"
)

// Scanner finds the apps a host is serving: a *discover.Scanner.
type Scanner interface {
	Scan(ctx context.Context, host string) (discover.Result, error)
}

// Health says whether each app is answering: a *health.Cache. Lookup never
// blocks; Forget drops the addresses that are no longer on the launcher.
type Health interface {
	Lookup(appURL string) string
	Forget(keep map[string]bool)
}

// ImageFetcher loads the image at an address and names its media type:
// manifest.FetchImage with a client bound in.
type ImageFetcher func(ctx context.Context, imageURL string) (data []byte, mediaType string, err error)

// Server holds the dependencies. Build it with New.
type Server struct {
	custom     *custom.Store
	brands     *branding.Cache
	health     Health
	fetchImage ImageFetcher
	scanner    Scanner
	version    string
	log        *slog.Logger

	// One scan at a time: a scan opens hundreds of connections, and with no
	// login anyone on the network can ask for one.
	scanning    sync.Mutex
	scanTimeout time.Duration
}

// New returns a server keeping its apps in apps and finding new ones with
// scanner. health says which apps are answering; fetchImage loads an icon
// someone gives an app by address.
func New(apps *custom.Store, brands *branding.Cache, health Health, fetchImage ImageFetcher, scanner Scanner, version string, log *slog.Logger) *Server {
	return &Server{custom: apps, brands: brands, health: health, fetchImage: fetchImage, scanner: scanner, version: version, log: log, scanTimeout: 2 * time.Minute}
}

// Routes mounts the API on mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/discover", s.handleDiscover)
	mux.HandleFunc("GET /api/icons/{key}", s.handleIcon)
	mux.HandleFunc("GET /api/custom-apps", s.handleCustomList)
	mux.HandleFunc("POST /api/custom-apps", s.handleCustomAdd)
	mux.HandleFunc("PUT /api/custom-apps/{id}", s.handleCustomUpdate)
	mux.HandleFunc("DELETE /api/custom-apps/{id}", s.handleCustomRemove)
	mux.HandleFunc("GET /api/custom-apps/{id}/icon", s.handleCustomIcon)
	mux.HandleFunc("PUT /api/custom-apps/{id}/icon", s.handleCustomSetIcon)
	mux.HandleFunc("DELETE /api/custom-apps/{id}/icon", s.handleCustomClearIcon)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
}

// handleHealth names the app as well as its state. Every sibling app answers
// /api/health with {"status","version"}, so without "app" the Android shell
// could not tell HomeApps from another app when someone types the wrong port.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"app": "homeapps", "status": "ok", "version": s.version})
}

// discoverResponse is what a scan found. Added marks an address that is
// already on the launcher, so the client offers only the new ones.
type discoverResponse struct {
	Host      string       `json:"host"`
	OpenPorts int          `json:"open_ports"`
	Apps      []discovered `json:"apps"`
}

type discovered struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Port  int    `json:"port"`
	Added bool   `json:"added"`
}

// handleDiscover scans one host for apps and reports them. It adds nothing:
// the client shows the list and posts the ones a person picks to
// /api/custom-apps. Like every write here it takes JSON only, so a page on
// another site cannot start a scan through a visitor's browser.
func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host string `json:"host"`
	}
	if !readJSON(w, r, 4<<10, &body, `{"host": …}`) {
		return
	}
	if !s.scanning.TryLock() {
		writeError(w, http.StatusConflict, "HomeApps is already scanning a host; try again in a minute")
		return
	}
	defer s.scanning.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), s.scanTimeout)
	defer cancel()
	started := time.Now()
	res, err := s.scanner.Scan(ctx, body.Host)
	switch {
	case errors.Is(err, discover.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, discover.ErrNotLocal):
		writeError(w, http.StatusBadRequest, "HomeApps only scans hosts on the home network, and that one is not")
		return
	case errors.Is(err, discover.ErrUnresolved):
		writeError(w, http.StatusBadRequest, "HomeApps cannot find a host by that name")
		return
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "the scan took too long and was stopped")
		return
	case err != nil:
		// The client went away; nobody is left to read an answer.
		s.log.Info("discover: scan ended early", "host", body.Host, "err", err)
		writeError(w, http.StatusServiceUnavailable, "the scan was stopped")
		return
	}
	s.log.Info("discover: scanned", "host", res.Host, "open_ports", res.Open, "apps", len(res.Apps), "took", time.Since(started).Round(time.Millisecond))

	known := map[string]bool{}
	for _, a := range s.custom.List() {
		known[a.URL] = true
	}
	out := discoverResponse{Host: res.Host, OpenPorts: res.Open, Apps: []discovered{}}
	for _, a := range res.Apps {
		if isSelf(r.Host, res.Host, a.Port) {
			continue
		}
		out.Apps = append(out.Apps, discovered{Name: a.Name, URL: a.URL, Port: a.Port, Added: known[a.URL]})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// isSelf reports whether host:port is the address this request reached
// HomeApps at: the launcher is not one of its own apps. requestHost is the
// request's Host header. Pure.
func isSelf(requestHost, host string, port int) bool {
	h, p, err := net.SplitHostPort(requestHost)
	if err != nil {
		h, p = requestHost, "80"
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.EqualFold(h, host) && p == strconv.Itoa(port)
}

// brand is the icon URL and colour known for an app, either may be "".
func (s *Server) brand(appURL string) (icon, color string) {
	known := s.brands.Lookup(appURL)
	if known.HasIcon {
		icon = "/api/icons/" + known.Key
	}
	return icon, known.Color
}

// customApp is an app on the wire: the stored app plus its branding and
// whether it is answering ("up", "down", or "unknown" until its first check
// is in). CustomIcon says the icon is one someone gave it rather than its manifest's.
type customApp struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Icon       string `json:"icon"`
	Color      string `json:"color"`
	CustomIcon bool   `json:"custom_icon"`
	Health     string `json:"health"`
}

func (s *Server) wireApp(a custom.App) customApp {
	icon, color := s.brand(a.URL)
	out := customApp{ID: a.ID, Name: a.Name, URL: a.URL, Icon: icon, Color: color, Health: s.health.Lookup(a.URL)}
	if a.Icon != nil {
		// The digest changes with the picture, so a cached old one is never shown.
		sum := sha256.Sum256(a.Icon.Data)
		out.Icon = "/api/custom-apps/" + url.PathEscape(a.ID) + "/icon?v=" + hex.EncodeToString(sum[:6])
		out.CustomIcon = true
	}
	return out
}

// handleCustomList is every app on the launcher, by name. It is also what
// keeps the health checks going: an app is checked again when someone lists
// it and its last answer has gone stale, so nothing is polled while no
// launcher is open.
func (s *Server) handleCustomList(w http.ResponseWriter, r *http.Request) {
	apps := s.custom.List()
	out := make([]customApp, 0, len(apps))
	listed := make(map[string]bool, len(apps))
	for _, a := range apps {
		out = append(out, s.wireApp(a))
		listed[a.URL] = true
	}
	s.health.Forget(listed)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *Server) handleCustomAdd(w http.ResponseWriter, r *http.Request) {
	d, ok := readDraft(w, r)
	if !ok {
		return
	}
	app, err := s.custom.Add(d)
	if err != nil {
		s.writeCustomError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.wireApp(app))
}

func (s *Server) handleCustomUpdate(w http.ResponseWriter, r *http.Request) {
	d, ok := readDraft(w, r)
	if !ok {
		return
	}
	app, err := s.custom.Update(r.PathValue("id"), d)
	if err != nil {
		s.writeCustomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.wireApp(app))
}

func (s *Server) handleCustomRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.custom.Remove(r.PathValue("id")); err != nil {
		s.writeCustomError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCustomIcon(w http.ResponseWriter, r *http.Request) {
	app, ok := s.custom.Get(r.PathValue("id"))
	if !ok || app.Icon == nil {
		writeError(w, http.StatusNotFound, "no such icon")
		return
	}
	writeImage(w, app.Icon.Data, app.Icon.Type)
}

// iconBody is how an icon is given: the address of a picture for HomeApps to
// fetch once and keep, or the picture itself, base64-encoded.
type iconBody struct {
	URL  string `json:"url"`
	Data []byte `json:"data"`
	Type string `json:"type"` // optional; needed only for SVG
}

func (s *Server) handleCustomSetIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body iconBody
	if !readJSON(w, r, 2*custom.MaxIcon, &body, `{"url": …} or {"data": …}`) {
		return
	}
	if (body.URL == "") == (len(body.Data) == 0) {
		writeError(w, http.StatusBadRequest, `send either {"url": …} or {"data": …}`)
		return
	}
	if _, ok := s.custom.Get(id); !ok {
		s.writeCustomError(w, custom.ErrNotFound)
		return
	}
	img := custom.Image{Data: body.Data, Type: body.Type}
	if body.URL != "" {
		u, err := custom.CleanURL(body.URL)
		if err != nil {
			s.writeCustomError(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if img.Data, img.Type, err = s.fetchImage(ctx, u); err != nil {
			s.log.Info("apps: icon fetch failed", "url", u, "err", err)
			writeError(w, http.StatusBadRequest, "HomeApps could not load a picture from "+u)
			return
		}
	}
	app, err := s.custom.SetIcon(id, img)
	if err != nil {
		s.writeCustomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.wireApp(app))
}

func (s *Server) handleCustomClearIcon(w http.ResponseWriter, r *http.Request) {
	app, err := s.custom.ClearIcon(r.PathValue("id"))
	if err != nil {
		s.writeCustomError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.wireApp(app))
}

// readDraft decodes a {"name","url"} body. It insists on a JSON content type:
// HomeApps has no login, and a page elsewhere can POST a form to it, but it
// cannot send application/json across origins without a CORS preflight that
// this server never answers.
func readDraft(w http.ResponseWriter, r *http.Request) (custom.Draft, bool) {
	var d custom.Draft
	return d, readJSON(w, r, 16<<10, &d, `{"name": …, "url": …}`)
}

// readJSON decodes a JSON body of at most limit bytes into v, answering the
// request itself when it can't. shape names the expected body in the error.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any, shape string) bool {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send the body as application/json")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be "+shape)
		return false
	}
	return true
}

func (s *Server) writeCustomError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, custom.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, custom.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, custom.ErrDuplicate), errors.Is(err, custom.ErrFull):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.log.Error("apps: save failed", "path", s.custom.Path(), "err", err)
		writeError(w, http.StatusInternalServerError, "HomeApps could not save its apps")
	}
}

func (s *Server) handleIcon(w http.ResponseWriter, r *http.Request) {
	data, typ, ok := s.brands.Icon(r.PathValue("key"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such icon")
		return
	}
	writeImage(w, data, typ)
}

// writeImage serves an icon. Icons are other apps' bytes, or whatever someone
// uploaded, served from our origin. An SVG opened directly would run its
// scripts here, so it gets no permissions at all.
func writeImage(w http.ResponseWriter, data []byte, typ string) {
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
