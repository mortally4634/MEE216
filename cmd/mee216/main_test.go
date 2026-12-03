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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mee216/internal/engine"
)

type harness struct {
	env      *env
	out, err bytes.Buffer
}

func newHarness(stdin string, typed ...string) *harness {
	h := &harness{}
	h.env = &env{
		ctx: context.Background(), in: strings.NewReader(stdin), out: &h.out, errOut: &h.err,
		params: func(engine.Level) engine.KDFParams {
			return engine.KDFParams{Time: 1, MemoryKiB: 64, Threads: 1}
		},
		openBrowser: func(string) error { return errors.New("no browser in tests") },
		alert:       func(string) {},
	}
	if typed != nil {
		h.env.terminal = true
		h.env.readPassword = func() (string, error) {
			if len(typed) == 0 {
				return "", io.EOF
			}
			s := typed[0]
			typed = typed[1:]
			return s, nil
		}
	}
	return h
}

func (h *harness) run(t *testing.T, want int, args ...string) string {
	t.Helper()
	if got := run(h.env, args); got != want {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, got, want, &h.out, &h.err)
	}
	return h.out.String()
}

func tempFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLockVerifyUnlock(t *testing.T) {
	src := tempFile(t, "contents")
	newHarness("pw\n").run(t, 0, "lock", "--password-stdin", src)
	locked := src + ".mee216"
	newHarness("pw\n").run(t, 0, "verify", locked, "--password-stdin") // flags may come last
	dest := t.TempDir()
	out := newHarness("pw\r\n").run(t, 0, "unlock", "--password-stdin", "-o", dest, locked)
	if b, _ := os.ReadFile(filepath.Join(dest, "doc.txt")); string(b) != "contents" {
		t.Fatalf("%q", b)
	}
	if !strings.Contains(out, "doc.txt") {
		t.Fatalf("result not reported: %q", out)
	}
}

func TestTypedPasswordsMustMatch(t *testing.T) {
	src := tempFile(t, "x")
	h := newHarness("", "one", "two")
	h.run(t, 1, "lock", src)
	if _, err := os.Stat(src + ".mee216"); err == nil {
		t.Fatal("locked despite mismatch")
	}
	newHarness("", "same", "same").run(t, 0, "lock", src)
	newHarness("", "same").run(t, 0, "verify", src+".mee216")
}

func TestWrongPasswordFails(t *testing.T) {
	src := tempFile(t, "x")
	newHarness("pw\n").run(t, 0, "lock", "--password-stdin", src)
	h := newHarness("nope\n")
	h.run(t, 1, "unlock", "--password-stdin", src+".mee216")
	if !strings.Contains(h.err.String(), "Wrong password") {
		t.Fatalf("%q", h.err.String())
	}
}

func TestNoPasswordWithoutTerminalOrFlag(t *testing.T) {
	src := tempFile(t, "x")
	h := newHarness("pw\n")
	h.run(t, 1, "lock", src)
	if !strings.Contains(h.err.String(), "--password-stdin") {
		t.Fatalf("%q", h.err.String())
	}
}

func TestPasswordIsNotAnArgument(t *testing.T) {
	newHarness("").run(t, 2, "lock", "--password", "pw", tempFile(t, "x"))
}

func TestRecoveryKey(t *testing.T) {
	src := tempFile(t, "x")
	out := newHarness("pw\n").run(t, 0, "lock", "--password-stdin", "--recovery", src)
	var key string
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "MEE216-") {
			key = f
		}
	}
	if key == "" {
		t.Fatalf("no key shown: %q", out)
	}
	newHarness(key+"\n").run(t, 0, "verify", "--use-recovery", "--password-stdin", src+".mee216")
	newHarness(key+"\nnew password\n").run(t, 0, "passwd", "--use-recovery", "--password-stdin", src+".mee216")
	newHarness("new password\n").run(t, 0, "verify", "--password-stdin", src+".mee216")
}

func TestKeyfileAndInfo(t *testing.T) {
	src := tempFile(t, "x")
	kf := filepath.Join(t.TempDir(), "my.key")
	newHarness("").run(t, 0, "keyfile", kf)
	newHarness("").run(t, 1, "keyfile", kf)
	newHarness("pw\n").run(t, 0, "lock", "--password-stdin", "--keyfile", kf, "--level", "maximum", src)
	out := newHarness("").run(t, 0, "info", src+".mee216")
	if !strings.Contains(out, "Keyfile needed:  yes") || !strings.Contains(out, "16") {
		t.Fatalf("%q", out)
	}
	newHarness("pw\n").run(t, 1, "verify", "--password-stdin", src+".mee216")
	newHarness("pw\n").run(t, 0, "verify", "--password-stdin", "--keyfile", kf, src+".mee216")
}

func TestDeleteOriginalsAndHideName(t *testing.T) {
	src := tempFile(t, "x")
	newHarness("pw\n").run(t, 0, "lock", "--password-stdin", "--delete-originals", "--hide-name", src)
	if _, err := os.Stat(src); err == nil {
		t.Fatal("original kept")
	}
	es, _ := os.ReadDir(filepath.Dir(src))
	if len(es) != 1 || strings.Contains(es[0].Name(), "doc") {
		t.Fatalf("%v", es)
	}
}

func TestOneFailureStillProcessesTheRest(t *testing.T) {
	src := tempFile(t, "x")
	newHarness("pw\n").run(t, 1, "lock", "--password-stdin", filepath.Join(t.TempDir(), "missing"), src)
	if _, err := os.Stat(src + ".mee216"); err != nil {
		t.Fatal(err)
	}
}

func TestText(t *testing.T) {
	locked := newHarness("pw\nmeet at noon\n").run(t, 0, "text", "lock", "--password-stdin")
	if !strings.Contains(locked, "BEGIN MEE216 MESSAGE") {
		t.Fatalf("%q", locked)
	}
	out := newHarness("pw\n"+locked).run(t, 0, "text", "unlock", "--password-stdin")
	if out != "meet at noon\n" {
		t.Fatalf("%q", out)
	}
}

func TestSmallCommands(t *testing.T) {
	if out := newHarness("").run(t, 0, "genpass"); len(strings.Split(strings.TrimSpace(out), ".")) != 6 {
		t.Fatalf("%q", out)
	}
	if out := newHarness("").run(t, 0, "genpass", "--random", "--length", "30"); len(strings.TrimSpace(out)) != 30 {
		t.Fatalf("%q", out)
	}
	newHarness("").run(t, 0, "selftest")
	if out := newHarness("").run(t, 0, "version"); !strings.Contains(out, version) {
		t.Fatalf("%q", out)
	}
	if out := newHarness("").run(t, 0, "help"); !strings.Contains(out, "unlock") {
		t.Fatalf("%q", out)
	}
	if out := newHarness("").run(t, 0, "lock", "--help"); !strings.Contains(out, "unlock") {
		t.Fatalf("%q", out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"frobnicate"}, {"lock"}, {"lock", "--level", "extreme", "x"}, {"keyfile"},
		{"text"}, {"text", "shred"}, {"lock", "--bogus", "x"},
	} {
		newHarness("").run(t, 2, args...)
	}
}

func TestDroppingFilesOnTheProgramOpensTheWindow(t *testing.T) {
	a, b := tempFile(t, "x"), tempFile(t, "y")
	cmd, rest := classify([]string{a, b})
	if cmd != "app" || len(rest) != 2 || rest[0] != a {
		t.Fatalf("%s %v", cmd, rest)
	}
	if cmd, _ := classify(nil); cmd != "app" {
		t.Fatal(cmd)
	}
	if cmd, _ := classify([]string{"-psn_0_12345"}); cmd != "app" {
		t.Fatal(cmd) // added by old versions of macOS
	}
	if cmd, _ := classify([]string{"lock", a}); cmd != "lock" {
		t.Fatal(cmd)
	}
}

func TestAppServesUntilQuit(t *testing.T) {
	h := newHarness("")
	opened := make(chan string, 1)
	h.env.openBrowser = func(u string) error { opened <- u; return nil }
	file := tempFile(t, "x")
	exit := make(chan int, 1)
	go func() { exit <- run(h.env, []string{file}) }()

	var link string
	select {
	case link = <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("window never opened")
	}
	u, err := url.Parse(link)
	if err != nil || u.Hostname() != "127.0.0.1" {
		t.Fatalf("must only listen locally: %q %v", link, err)
	}
	q, _ := url.ParseQuery(u.Fragment)
	if q.Get("open") != file {
		t.Fatalf("file not passed on: %q", link)
	}
	post := func(path, token, body string) (int, map[string]string) {
		r, _ := http.NewRequest("POST", "http://"+u.Host+path, strings.NewReader(body))
		r.Header.Set("X-MEE216-Token", token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]string
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	code, out := post("/api/session", "", `{"code":"`+q.Get("code")+`"}`)
	if code != 200 {
		t.Fatal(code)
	}
	post("/api/quit", out["token"], "")
	select {
	case c := <-exit:
		if c != 0 {
			t.Fatalf("exit %d: %s", c, &h.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
}

func TestAppPrintsTheLinkIfNoBrowserOpens(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	h := newHarness("")
	h.env.ctx = ctx
	var alerted string
	h.env.alert = func(s string) { alerted = s }
	h.run(t, 0, "app")
	if !strings.Contains(h.out.String(), "http://127.0.0.1:") || !strings.Contains(alerted, "http://127.0.0.1:") {
		t.Fatalf("out=%q alert=%q", h.out.String(), alerted)
	}
}

func TestWindowFailureIsShownEvenWithoutAConsole(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	h := newHarness("")
	var alerted string
	h.env.alert = func(s string) { alerted = s }
	_, port, _ := net.SplitHostPort(busy.Addr().String())
	h.run(t, 1, "app", "--port", port)
	if !strings.Contains(alerted, "could not be started") {
		t.Fatalf("%q", alerted)
	}
}

func TestControlCharactersAreNotSentToTheTerminal(t *testing.T) {
	if got := printable("a\x1b]0;owned\x07b\nc é"); got != "a?]0;owned?b?c é" {
		t.Fatalf("%q", got)
	}
}

// One program serves both double-clicking and the command line on Windows.
func TestWhenToCloseTheConsole(t *testing.T) {
	for _, c := range []struct {
		processes int
		command   string
		want      bool
	}{
		{0, "app", true},   // started with no console at all
		{1, "app", true},   // a console that Windows opened just for us
		{2, "app", false},  // run from a terminal: keep talking to it
		{1, "lock", false}, // a command needs somewhere to ask for the password
		{0, "lock", false},
	} {
		if got := windowOnly(c.processes, c.command); got != c.want {
			t.Errorf("%d processes, %q: got %v", c.processes, c.command, got)
		}
	}
}
