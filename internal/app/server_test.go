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

package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mee216/internal/engine"
)

type client struct {
	t     *testing.T
	s     *Server
	web   *httptest.Server
	token string
}

func newClient(t *testing.T) *client {
	t.Helper()
	web := httptest.NewUnstartedServer(nil)
	s, err := New(Options{Host: web.Listener.Addr().String(), DefaultDir: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s.params = func(engine.Level) engine.KDFParams {
		return engine.KDFParams{Time: 1, MemoryKiB: 64, Threads: 1}
	}
	web.Config.Handler = s
	web.Start()
	t.Cleanup(func() { s.Close(); web.Close() })
	c := &client{t: t, s: s, web: web}
	u, err := url.Parse(s.LaunchURL())
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Token string }
	if code := c.call("POST", "/api/session", map[string]string{"code": strings.TrimPrefix(u.Fragment, "code=")}, &out); code != 200 {
		t.Fatalf("session: %d", code)
	}
	c.token = out.Token
	return c
}

func (c *client) request(method, path string, body io.Reader, edit func(*http.Request)) *http.Response {
	c.t.Helper()
	r, err := http.NewRequest(method, c.web.URL+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.token != "" {
		r.Header.Set("X-MEE216-Token", c.token)
	}
	if edit != nil {
		edit(r)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	return res
}

func (c *client) call(method, path string, in, out any) int {
	c.t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	res := c.request(method, path, body, nil)
	defer res.Body.Close()
	if out != nil && res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func (c *client) start(req map[string]any) jobStatus {
	c.t.Helper()
	var st jobStatus
	if code := c.call("POST", "/api/jobs", req, &st); code != 200 {
		c.t.Fatalf("start %v: %d", req["op"], code)
	}
	return st
}

func (c *client) wait(id string) jobStatus {
	c.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		var st jobStatus
		if code := c.call("GET", "/api/jobs/"+id, nil, &st); code != 200 {
			c.t.Fatalf("status: %d", code)
		}
		switch st.State {
		case stateDone, stateError, stateCancelled:
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("job did not finish")
	return jobStatus{}
}

func file(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRequestsWithoutTheTokenAreRefused(t *testing.T) {
	c := newClient(t)
	for _, token := range []string{"", "wrong", c.token + "x"} {
		other := *c
		other.token = token
		for _, p := range []string{"/api/state", "/api/browse", "/api/jobs/1"} {
			if code := other.call("GET", p, nil, nil); code != 401 {
				t.Errorf("%q %s: %d", token, p, code)
			}
		}
	}
}

func TestLaunchCodeWorksOnce(t *testing.T) {
	c := newClient(t)
	u, _ := url.Parse(c.s.LaunchURL())
	code := map[string]string{"code": strings.TrimPrefix(u.Fragment, "code=")}
	if got := c.call("POST", "/api/session", code, nil); got != 200 {
		t.Fatalf("first use: %d", got)
	}
	if got := c.call("POST", "/api/session", code, nil); got != 401 {
		t.Fatalf("second use: %d", got)
	}
	if got := c.call("POST", "/api/session", map[string]string{"code": ""}, nil); got != 401 {
		t.Fatalf("empty: %d", got)
	}
	if strings.Contains(c.s.LaunchURL(), c.token) {
		t.Fatal("session token appears in the address")
	}
}

func TestForeignHostAndOriginAreRefused(t *testing.T) {
	c := newClient(t)
	res := c.request("GET", "/api/state", nil, func(r *http.Request) { r.Host = "evil.example:80" })
	if res.StatusCode != 403 {
		t.Fatalf("DNS rebinding host: %d", res.StatusCode)
	}
	res = c.request("GET", "/", nil, func(r *http.Request) { r.Host = "evil.example" })
	if res.StatusCode != 403 {
		t.Fatalf("page via foreign host: %d", res.StatusCode)
	}
	res = c.request("POST", "/api/ping", nil, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
	if res.StatusCode != 403 {
		t.Fatalf("foreign origin: %d", res.StatusCode)
	}
}

func TestPageAndSecurityHeaders(t *testing.T) {
	c := newClient(t)
	for path, want := range map[string]string{"/": "MEE216", "/app.js": "fetch"} {
		res := c.request("GET", path, nil, nil)
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(b), want) {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		csp := res.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") ||
			res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			res.Header.Get("Referrer-Policy") != "no-referrer" ||
			res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s headers: %v", path, res.Header)
		}
	}
}

func TestPageNeverLoadsAnythingFromTheInternet(t *testing.T) {
	for _, name := range []string{"web/index.html", "web/app.js"} {
		b, err := assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"http://", "https://", "innerHTML", "eval(", "style=\"", "onclick="} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
}

func TestLockUnlockVerifyJobs(t *testing.T) {
	c := newClient(t)
	src := file(t, "contents")
	st := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{src}, "password": "pw",
		"wantRecovery": true}).ID)
	if st.State != stateDone || len(st.Items) != 1 || st.Items[0].Output != src+".mee216" {
		t.Fatalf("%+v", st)
	}
	if !strings.HasPrefix(st.RecoveryKey, "MEE216-") {
		t.Fatalf("recovery key %q", st.RecoveryKey)
	}
	locked, recovery := st.Items[0].Output, st.RecoveryKey

	var info map[string]any
	if code := c.call("GET", "/api/inspect?path="+url.QueryEscape(locked), nil, &info); code != 200 ||
		info["hasRecovery"] != true || info["needsKeyfile"] != false {
		t.Fatalf("%d %v", code, info)
	}

	st = c.wait(c.start(map[string]any{"op": "verify", "paths": []string{locked}, "password": "pw"}).ID)
	if st.State != stateDone || st.Items[0].Summary == nil || st.Items[0].Summary.Name != "doc.txt" {
		t.Fatalf("%+v", st)
	}
	dest := t.TempDir()
	st = c.wait(c.start(map[string]any{"op": "unlock", "paths": []string{locked},
		"recoveryKey": recovery, "dest": dest}).ID)
	if st.State != stateDone {
		t.Fatalf("%+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "doc.txt")); string(b) != "contents" {
		t.Fatalf("%q", b)
	}
}

func TestOneBadItemDoesNotStopTheRest(t *testing.T) {
	c := newClient(t)
	good := file(t, "x")
	st := c.wait(c.start(map[string]any{"op": "lock", "password": "pw",
		"paths": []string{filepath.Join(t.TempDir(), "missing"), good}}).ID)
	if st.State != stateError || st.Items[0].Error == "" || st.Items[1].Output == "" {
		t.Fatalf("%+v", st)
	}
}

func TestNoRecoveryKeyShownWhenNothingWasLocked(t *testing.T) {
	c := newClient(t)
	st := c.wait(c.start(map[string]any{"op": "lock", "password": "pw", "wantRecovery": true,
		"paths": []string{filepath.Join(t.TempDir(), "missing")}}).ID)
	if st.RecoveryKey != "" {
		t.Fatal("key offered for nothing")
	}
}

func TestChangePasswordJob(t *testing.T) {
	c := newClient(t)
	src := file(t, "x")
	locked := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{src}, "password": "a"}).ID).Items[0].Output
	st := c.wait(c.start(map[string]any{"op": "passwd", "paths": []string{locked}, "password": "a", "newPassword": "b"}).ID)
	if st.State != stateDone {
		t.Fatalf("%+v", st)
	}
	st = c.wait(c.start(map[string]any{"op": "verify", "paths": []string{locked}, "password": "b"}).ID)
	if st.State != stateDone {
		t.Fatalf("%+v", st)
	}
}

func TestDroppedFileRoundTrip(t *testing.T) {
	c := newClient(t)
	dest := t.TempDir()
	st := c.start(map[string]any{"op": "lock", "password": "pw", "dest": dest,
		"upload": map[string]any{"name": "drop.bin", "size": 5}})
	if st.State != stateWaiting {
		t.Fatalf("%+v", st)
	}
	res := c.request("PUT", "/api/jobs/"+st.ID+"/data", strings.NewReader("hello"), nil)
	res.Body.Close()
	st = c.wait(st.ID)
	if st.State != stateDone || st.Items[0].Output != filepath.Join(dest, "drop.bin.mee216") {
		t.Fatalf("%+v", st)
	}
	again := c.request("PUT", "/api/jobs/"+st.ID+"/data", strings.NewReader("hello"), nil)
	if again.StatusCode != 409 {
		t.Fatalf("second upload: %d", again.StatusCode)
	}

	sealed, _ := os.ReadFile(st.Items[0].Output)
	out := c.start(map[string]any{"op": "unlock", "password": "pw",
		"upload": map[string]any{"name": "drop.bin.mee216", "size": len(sealed)}})
	c.request("PUT", "/api/jobs/"+out.ID+"/data", bytes.NewReader(sealed), nil).Body.Close()
	out = c.wait(out.ID)
	if out.State != stateDone || filepath.Dir(out.Items[0].Output) != c.s.defaultDir {
		t.Fatalf("%+v", out)
	}
}

func TestCancelWaitingJob(t *testing.T) {
	c := newClient(t)
	st := c.start(map[string]any{"op": "lock", "password": "pw",
		"upload": map[string]any{"name": "f", "size": 5}})
	if code := c.call("DELETE", "/api/jobs/"+st.ID, nil, nil); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	if got := c.wait(st.ID); got.State != stateCancelled {
		t.Fatalf("%+v", got)
	}
}

func TestInvalidJobsAreRefused(t *testing.T) {
	c := newClient(t)
	for name, req := range map[string]map[string]any{
		"unknown op":    {"op": "destroy", "paths": []string{"x"}, "password": "p"},
		"no input":      {"op": "lock", "password": "p"},
		"no password":   {"op": "lock", "paths": []string{"x"}},
		"relative":      {"op": "lock", "paths": []string{"x"}, "password": "p"},
		"passwd empty":  {"op": "passwd", "paths": []string{c.s.defaultDir}, "password": "p"},
		"passwd drop":   {"op": "passwd", "password": "p", "newPassword": "q", "upload": map[string]any{"name": "f", "size": 1}},
		"relative dest": {"op": "lock", "paths": []string{c.s.defaultDir}, "password": "p", "dest": "rel"},
	} {
		if code := c.call("POST", "/api/jobs", req, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestText(t *testing.T) {
	c := newClient(t)
	var locked struct{ Text, RecoveryKey string }
	if code := c.call("POST", "/api/text", map[string]any{"op": "lock", "text": "hi", "password": "pw", "wantRecovery": true}, &locked); code != 200 {
		t.Fatal(code)
	}
	var opened struct{ Text string }
	if code := c.call("POST", "/api/text", map[string]any{"op": "unlock", "text": locked.Text, "recoveryKey": locked.RecoveryKey}, &opened); code != 200 || opened.Text != "hi" {
		t.Fatal(code, opened)
	}
	if code := c.call("POST", "/api/text", map[string]any{"op": "unlock", "text": locked.Text, "password": "no"}, nil); code != 400 {
		t.Fatal(code)
	}
}

func TestBrowse(t *testing.T) {
	c := newClient(t)
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "zsub"), 0o755)
	os.WriteFile(filepath.Join(dir, "b.mee216"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0o644)
	var got listing
	if code := c.call("GET", "/api/browse?path="+url.QueryEscape(dir), nil, &got); code != 200 {
		t.Fatal(code)
	}
	if got.Parent != filepath.Dir(dir) || len(got.Entries) != 3 || got.Entries[0].Name != "zsub" ||
		!got.Entries[0].Dir || !got.Entries[1].Hidden || !got.Entries[2].Locked || got.Entries[2].Size != 5 {
		t.Fatalf("%+v", got)
	}
	if code := c.call("GET", "/api/browse", nil, &got); code != 200 || got.Path == "" {
		t.Fatal("default folder", code)
	}
	if code := c.call("GET", "/api/browse?path=relative", nil, nil); code != 400 {
		t.Fatal("relative", code)
	}
}

func TestHelpers(t *testing.T) {
	c := newClient(t)
	var state struct {
		Version, DefaultDir string
		Layers              []string
	}
	if c.call("GET", "/api/state", nil, &state) != 200 || len(state.Layers) != 16 || state.Version != "test" {
		t.Fatalf("%+v", state)
	}
	var gen struct{ Password string }
	if c.call("POST", "/api/genpass", map[string]any{"kind": "words"}, &gen) != 200 || strings.Count(gen.Password, ".") != 5 {
		t.Fatalf("%+v", gen)
	}
	var strength struct{ Score int }
	if c.call("POST", "/api/strength", map[string]string{"password": gen.Password}, &strength) != 200 || strength.Score < 3 {
		t.Fatalf("%+v", strength)
	}
	kf := filepath.Join(t.TempDir(), "k.key")
	if c.call("POST", "/api/keyfile", map[string]string{"path": kf}, nil) != 200 {
		t.Fatal("keyfile")
	}
	if c.call("POST", "/api/keyfile", map[string]string{"path": kf}, nil) != 400 {
		t.Fatal("keyfile overwritten")
	}
	var test struct{ OK bool }
	if c.call("POST", "/api/selftest", nil, &test) != 200 || !test.OK {
		t.Fatal("selftest")
	}
}

func TestQuit(t *testing.T) {
	c := newClient(t)
	if c.call("POST", "/api/quit", nil, nil) != 200 {
		t.Fatal("quit")
	}
	select {
	case <-c.s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server did not ask to stop")
	}
}

func TestIdleServerStops(t *testing.T) {
	c := newClient(t)
	if c.s.idleFor(time.Now()) > time.Second {
		t.Fatal("recent request should count as activity")
	}
	later := time.Now().Add(idleLimit + time.Minute)
	if !c.s.shouldStop(later) {
		t.Fatal("idle server should stop")
	}
	st := c.start(map[string]any{"op": "lock", "password": "pw", "upload": map[string]any{"name": "f", "size": 5}})
	pr, pw := io.Pipe()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		c.request("PUT", "/api/jobs/"+st.ID+"/data", pr, func(r *http.Request) { r.ContentLength = 5 }).Body.Close()
	}()
	pw.Write([]byte("he"))
	for i := 0; i < 200 && !c.s.busy(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if c.s.shouldStop(later) {
		t.Fatal("must not stop in the middle of work")
	}
	pw.Write([]byte("llo"))
	pw.Close()
	<-finished
}

func TestRevealOnlyShowsOurOwnResults(t *testing.T) {
	c := newClient(t)
	var shown []string
	c.s.reveal = func(p string) error { shown = append(shown, p); return nil }
	src := file(t, "x")
	st := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{src}, "password": "pw"}).ID)
	if code := c.call("POST", "/api/reveal", map[string]string{"path": st.Items[0].Output}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := c.call("POST", "/api/reveal", map[string]string{"path": src}, nil); code != 400 {
		t.Fatal("revealed an arbitrary path", code)
	}
	if len(shown) != 1 || shown[0] != st.Items[0].Output {
		t.Fatalf("%v", shown)
	}
}

func TestInspectDroppedFile(t *testing.T) {
	c := newClient(t)
	kf := file(t, "key material")
	src := file(t, strings.Repeat("x", 5000))
	st := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{src}, "password": "pw", "keyfile": kf}).ID)
	sealed, err := os.ReadFile(st.Items[0].Output)
	if err != nil {
		t.Fatal(err)
	}
	res := c.request("POST", "/api/inspect", bytes.NewReader(sealed[:1024]), nil)
	defer res.Body.Close()
	var info map[string]any
	json.NewDecoder(res.Body).Decode(&info)
	if res.StatusCode != 200 || info["locked"] != true || info["needsKeyfile"] != true {
		t.Fatalf("%d %v", res.StatusCode, info)
	}
	res = c.request("POST", "/api/inspect", strings.NewReader("just text"), nil)
	defer res.Body.Close()
	info = nil
	json.NewDecoder(res.Body).Decode(&info)
	if res.StatusCode != 200 || info["locked"] != false {
		t.Fatalf("%d %v", res.StatusCode, info)
	}
}

// Dropped files run one job each; they must share one recovery key.
func TestRecoveryKeyCanBeSharedBetweenJobs(t *testing.T) {
	c := newClient(t)
	first := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{file(t, "a")},
		"password": "pw", "wantRecovery": true}).ID)
	second := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{file(t, "b")},
		"password": "pw", "wantRecovery": true, "newRecoveryKey": first.RecoveryKey}).ID)
	if second.State != stateDone || second.RecoveryKey != first.RecoveryKey {
		t.Fatalf("%+v", second)
	}
	st := c.wait(c.start(map[string]any{"op": "verify", "paths": []string{second.Items[0].Output},
		"recoveryKey": first.RecoveryKey}).ID)
	if st.State != stateDone {
		t.Fatalf("%+v", st)
	}
	if code := c.call("POST", "/api/jobs", map[string]any{"op": "lock", "paths": []string{file(t, "c")},
		"password": "pw", "wantRecovery": true, "newRecoveryKey": "MEE216-nonsense"}, nil); code != 400 {
		t.Fatalf("bad key accepted: %d", code)
	}
}

// A finished upload must leave its connection usable: browsers reuse it.
func TestConnectionStaysHealthyAfterAnUpload(t *testing.T) {
	c := newClient(t)
	transport := &http.Transport{MaxConnsPerHost: 1}
	defer transport.CloseIdleConnections()
	one := &http.Client{Transport: transport}
	do := func(method, path string, body io.Reader) (int, []byte) {
		r, _ := http.NewRequest(method, c.web.URL+path, body)
		r.Header.Set("X-MEE216-Token", c.token)
		res, err := one.Do(r)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}
	// Both a success and an early failure that leaves data unread.
	locked := c.wait(c.start(map[string]any{"op": "lock", "paths": []string{file(t, strings.Repeat("x", 3_000_000))}, "password": "pw"}).ID)
	sealed, err := os.ReadFile(locked.Items[0].Output)
	if err != nil {
		t.Fatal(err)
	}
	for round := range 20 {
		password := []string{"pw", "wrong"}[round%2]
		job, _ := json.Marshal(map[string]any{"op": "verify", "password": password,
			"upload": map[string]any{"name": "f.mee216", "size": len(sealed)}})
		_, b := do("POST", "/api/jobs", bytes.NewReader(job))
		var st jobStatus
		json.Unmarshal(b, &st)
		code, b := do("PUT", "/api/jobs/"+st.ID+"/data", bytes.NewReader(sealed))
		if code != 200 || !json.Valid(b) {
			t.Fatalf("round %d upload: %d %q", round, code, b)
		}
		code, b = do("POST", "/api/text", strings.NewReader(`{"op":"lock","text":"hi","password":"pw"}`))
		if code != 200 || !bytes.Contains(b, []byte("BEGIN MEE216")) {
			t.Fatalf("round %d: request after upload got %d %q", round, code, b)
		}
	}
}

func TestCancelInterruptsAStalledUpload(t *testing.T) {
	c := newClient(t)
	dest := t.TempDir()
	st := c.start(map[string]any{"op": "lock", "password": "pw", "dest": dest,
		"upload": map[string]any{"name": "f", "size": 1_000_000}})
	pr, pw := io.Pipe()
	defer pw.Close()
	go func() {
		r, _ := http.NewRequest("PUT", c.web.URL+"/api/jobs/"+st.ID+"/data", pr)
		r.Header.Set("X-MEE216-Token", c.token)
		r.ContentLength = 1_000_000
		if res, err := http.DefaultClient.Do(r); err == nil {
			res.Body.Close()
		}
	}()
	pw.Write([]byte("only the start"))
	for i := 0; i < 200 && !c.s.busy(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	c.call("DELETE", "/api/jobs/"+st.ID, nil, nil)
	if got := c.wait(st.ID); got.State != stateCancelled {
		t.Fatalf("%+v", got)
	}
	if left, _ := os.ReadDir(dest); len(left) != 0 {
		t.Fatalf("partial output left: %v", left)
	}
}

// The window is a plain HTML page: the browser's own look, and little to load.
func TestPageIsPlainAndSmall(t *testing.T) {
	files, err := assets.ReadDir("web")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, f := range files {
		b, err := assets.ReadFile("web/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		total += len(b)
		if f.Name() != "index.html" && f.Name() != "app.js" {
			t.Errorf("unexpected file %s", f.Name())
		}
		for _, styling := range []string{"stylesheet", "<style", "<img", "className", ".style.", "class=\""} {
			if strings.Contains(string(b), styling) {
				t.Errorf("%s contains %q", f.Name(), styling)
			}
		}
	}
	if total > 45_000 {
		t.Errorf("the page is %d bytes", total)
	}
	c := newClient(t)
	for _, gone := range []string{"/style.css", "/icon.svg"} {
		res := c.request("GET", gone, nil, nil)
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Errorf("%s: %d", gone, res.StatusCode)
		}
	}
	res := c.request("GET", "/", nil, nil)
	res.Body.Close()
	if csp := res.Header.Get("Content-Security-Policy"); strings.Contains(csp, "style-src") {
		t.Errorf("styles are not needed: %s", csp)
	}
}
