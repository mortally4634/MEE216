// This file is part of "MEE216"
//
// Copyright (C) 2026 mortally4634
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version, with the HWABAG License Modifier applied.
//
// The HWABAG License Modifier requires the inclusion of an additional image (HWABAG.png)
// in the top level this software's directory tree. This content is clearly
// separable from functional elements and does not restrict user freedoms.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// Modifier text is available in LICENSE file provided with this software

// Package app serves the MEE216 window: a small web page, shown by the user's
// own browser, talking to this program over the loopback interface only.
//
// Because the server can read and write the user's files, every request is
// checked: the Host header (against DNS rebinding), the Origin header, and a
// random session token that only the page opened by this program receives.
package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"runtime"
	"sync"
	"time"

	"mee216/internal/engine"
)

//go:embed web
var assets embed.FS

const (
	tokenHeader  = "X-MEE216-Token"
	codeLifetime = 10 * time.Minute
	idleLimit    = 30 * time.Minute // with no page open, the program stops
	maxJSON      = 1 << 20
	maxTextJSON  = 32 << 20
)

// Options configure a Server.
type Options struct {
	Host       string // the exact "127.0.0.1:port" the server is reached at
	DefaultDir string // where results of dropped files are saved
	Version    string
}

// Server is the handler behind the window.
type Server struct {
	host, defaultDir, version string
	token                     string
	mux                       *http.ServeMux

	params func(engine.Level) engine.KDFParams // replaced by tests
	reveal func(path string) error             // replaced by tests

	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
	heavy  chan struct{} // one memory-hungry operation at a time

	done     chan struct{}
	quitOnce sync.Once

	mu       sync.Mutex
	codes    map[string]time.Time // unused launch codes and their expiry
	jobs     map[string]*job
	outputs  map[string]bool // results the page may ask to show
	nextJob  int
	lastSeen time.Time
	active   int // operations in progress
	closed   bool
}

func randomString() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// New prepares a server. Call Close when finished with it.
func New(o Options) (*Server, error) {
	if o.Host == "" || o.DefaultDir == "" {
		return nil, errors.New("app: a host and default folder are required")
	}
	token, err := randomString()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		host: o.Host, defaultDir: o.DefaultDir, version: o.Version, token: token,
		params: engine.Level.Params, reveal: revealInFileManager,
		ctx: ctx, cancel: cancel,
		heavy: make(chan struct{}, 1), done: make(chan struct{}),
		codes: map[string]time.Time{}, jobs: map[string]*job{}, outputs: map[string]bool{},
		lastSeen: time.Now(),
	}
	if err := s.routes(); err != nil {
		cancel()
		return nil, err
	}
	go s.watchIdle()
	return s, nil
}

func (s *Server) routes() error {
	web, err := fs.Sub(assets, "web")
	if err != nil {
		return err
	}
	s.mux = http.NewServeMux()
	files := http.FileServerFS(web)
	s.mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Clean(r.URL.Path) {
		case "/", "/app.js":
			files.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	s.mux.HandleFunc("POST /api/session", s.handleSession)
	for pattern, handler := range map[string]http.HandlerFunc{
		"GET /api/state":          s.handleState,
		"POST /api/ping":          s.handlePing,
		"GET /api/browse":         s.handleBrowse,
		"GET /api/inspect":        s.handleInspect,
		"POST /api/inspect":       s.handleInspectData,
		"POST /api/jobs":          s.handleStartJob,
		"GET /api/jobs/{id}":      s.handleJobStatus,
		"PUT /api/jobs/{id}/data": s.handleUpload,
		"DELETE /api/jobs/{id}":   s.handleCancel,
		"POST /api/text":          s.handleText,
		"POST /api/genpass":       s.handleGenerate,
		"POST /api/strength":      s.handleStrength,
		"POST /api/keyfile":       s.handleKeyfile,
		"POST /api/selftest":      s.handleSelfTest,
		"POST /api/reveal":        s.handleReveal,
		"POST /api/quit":          s.handleQuit,
	} {
		s.mux.Handle(pattern, s.authorized(handler))
	}
	return nil
}

// ServeHTTP applies the checks that every request must pass.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; img-src data:; "+
		"connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")

	if r.Host != s.host {
		fail(w, http.StatusForbidden, "unrecognised address")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.host {
		fail(w, http.StatusForbidden, "requests from other sites are refused")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) authorized(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(tokenHeader)), []byte(s.token)) != 1 {
			fail(w, http.StatusUnauthorized, "this window is no longer connected; start MEE216 again")
			return
		}
		s.touch()
		next(w, r)
	})
}

// LaunchURL returns an address containing a new single-use code. The code sits
// after "#", so it is never sent in a request line or a Referer header.
func (s *Server) LaunchURL() string {
	code, err := randomString()
	if err != nil {
		panic("the system random generator failed: " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[code] = time.Now().Add(codeLifetime)
	return "http://" + s.host + "/#code=" + code
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !decode(w, r, &in, maxJSON) {
		return
	}
	s.mu.Lock()
	expiry, ok := s.codes[in.Code]
	delete(s.codes, in.Code)
	s.mu.Unlock()
	if !ok || time.Now().After(expiry) {
		fail(w, http.StatusUnauthorized, "this link has already been used or has expired")
		return
	}
	s.touch()
	reply(w, map[string]string{"token": s.token})
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	reply(w, map[string]any{
		"version": s.version, "defaultDir": s.defaultDir,
		"layers": engine.LayerNames(), "os": runtime.GOOS,
	})
}

func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request) {
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) handleQuit(w http.ResponseWriter, _ *http.Request) {
	reply(w, map[string]bool{"ok": true})
	s.quit()
}

func (s *Server) quit() { s.quitOnce.Do(func() { close(s.done) }) }

// Done is closed when the program should stop.
func (s *Server) Done() <-chan struct{} { return s.done }

// Close cancels running work and waits for it to clean up.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.work.Wait()
}

func (s *Server) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSeen = time.Now()
}

// begin registers an operation so that the program does not stop during it.
func (s *Server) begin() (end func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	s.active++
	s.work.Add(1)
	return func() {
		s.mu.Lock()
		s.active--
		s.lastSeen = time.Now()
		s.mu.Unlock()
		s.work.Done()
	}, true
}

func (s *Server) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active > 0
}

func (s *Server) idleFor(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Sub(s.lastSeen)
}

func (s *Server) shouldStop(now time.Time) bool {
	return !s.busy() && s.idleFor(now) > idleLimit
}

func (s *Server) watchIdle() {
	const every = time.Minute
	t := time.NewTicker(every)
	defer t.Stop()
	last := time.Now().Round(0)
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			// After the computer sleeps, give the page a chance to check in.
			if wall := now.Round(0); wall.Sub(last) > 2*every {
				s.touch()
			}
			last = now.Round(0)
			if s.shouldStop(now) {
				s.quit()
				return
			}
		}
	}
}

func decode(w http.ResponseWriter, r *http.Request, into any, limit int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := d.Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "that is too large; save it as a file instead")
		} else if !errors.Is(err, io.ErrUnexpectedEOF) {
			fail(w, http.StatusBadRequest, "the request could not be read")
		} else {
			fail(w, http.StatusBadRequest, "the request was incomplete")
		}
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v) // the page going away is not our problem
}

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
