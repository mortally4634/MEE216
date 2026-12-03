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
	"cmp"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"mee216/internal/engine"
	"mee216/internal/friendly"
	"mee216/internal/passwords"
	"mee216/internal/vault"
)

const maxEntries = 5000

type entry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Dir    bool   `json:"dir"`
	Hidden bool   `json:"hidden"`
	Locked bool   `json:"locked"`
	Size   int64  `json:"size"`
}

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type listing struct {
	Path      string  `json:"path"`
	Parent    string  `json:"parent"`
	Entries   []entry `json:"entries"`
	Places    []place `json:"places"`
	Truncated bool    `json:"truncated"`
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// places lists useful starting points for the file picker.
func places(defaultDir string) []place {
	var out []place
	add := func(name, path string) {
		if isDir(path) {
			out = append(out, place{name, path})
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		add("Home", home)
		for _, name := range []string{"Desktop", "Documents", "Downloads", "Pictures"} {
			add(name, filepath.Join(home, name))
		}
	}
	switch runtime.GOOS {
	case "windows":
		for letter := 'A'; letter <= 'Z'; letter++ {
			drive := string(letter) + `:\`
			add("Drive "+string(letter)+":", drive)
		}
	case "darwin":
		add("Disks", "/Volumes")
	default:
		add("Computer", "/")
		add("Removable media", "/media")
		add("Mounted disks", "/run/media")
	}
	return out
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = s.defaultDir
		if home, err := os.UserHomeDir(); err == nil {
			dir = home
		}
	}
	if !filepath.IsAbs(dir) {
		fail(w, http.StatusBadRequest, "full file paths are required")
		return
	}
	dir = filepath.Clean(dir)
	found, err := os.ReadDir(dir)
	if err != nil {
		fail(w, http.StatusBadRequest, friendly.Message(err))
		return
	}
	out := listing{Path: dir, Entries: []entry{}, Places: places(s.defaultDir)}
	if parent := filepath.Dir(dir); parent != dir {
		out.Parent = parent
	}
	if len(found) > maxEntries {
		found, out.Truncated = found[:maxEntries], true
	}
	for _, d := range found {
		full := filepath.Join(dir, d.Name())
		st, err := os.Stat(full) // follows links, as locking does
		if err != nil || !(st.IsDir() || st.Mode().IsRegular()) {
			continue
		}
		e := entry{Name: d.Name(), Path: full, Dir: st.IsDir(), Hidden: strings.HasPrefix(d.Name(), ".")}
		if !e.Dir {
			e.Size = st.Size()
			e.Locked = strings.HasSuffix(strings.ToLower(e.Name), vault.Ext)
		}
		out.Entries = append(out.Entries, e)
	}
	slices.SortFunc(out.Entries, func(a, b entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name))
	})
	reply(w, out)
}

func describe(info engine.Info, err error) map[string]any {
	if err != nil {
		return map[string]any{"locked": false, "reason": friendly.Message(err)}
	}
	return map[string]any{
		"locked": true, "needsKeyfile": info.NeedsKeyfile, "hasRecovery": info.HasRecovery,
		"memoryMiB": info.Params.MemoryKiB / 1024,
	}
}

func (s *Server) handleInspect(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if !filepath.IsAbs(p) {
		fail(w, http.StatusBadRequest, "full file paths are required")
		return
	}
	reply(w, describe(vault.Inspect(p)))
}

// handleInspectData looks at the first bytes of a dropped file.
func (s *Server) handleInspectData(w http.ResponseWriter, r *http.Request) {
	start, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		fail(w, http.StatusBadRequest, "only the start of the file is needed")
		return
	}
	reply(w, describe(engine.Inspect(bytes.NewReader(start))))
}

type textRequest struct {
	Op           string `json:"op"`
	Text         string `json:"text"`
	Password     string `json:"password"`
	Keyfile      string `json:"keyfile"`
	RecoveryKey  string `json:"recoveryKey"`
	Level        int    `json:"level"`
	WantRecovery bool   `json:"wantRecovery"`
}

func (s *Server) handleText(w http.ResponseWriter, r *http.Request) {
	var in textRequest
	if !decode(w, r, &in, maxTextJSON) {
		return
	}
	end, ok := s.begin()
	if !ok {
		fail(w, http.StatusServiceUnavailable, "MEE216 is closing")
		return
	}
	defer end()
	select {
	case s.heavy <- struct{}{}:
		defer func() { <-s.heavy }()
	case <-r.Context().Done():
		fail(w, http.StatusServiceUnavailable, "the request was interrupted; please try again")
		return
	}

	out := map[string]string{}
	var err error
	switch in.Op {
	case opLock:
		o := vault.LockOptions{Password: in.Password, Keyfile: in.Keyfile, Params: s.params(engine.Level(in.Level))}
		if in.WantRecovery {
			o.RecoveryKey, err = engine.NewRecoveryKey()
		}
		if err == nil {
			out["text"], err = vault.LockText(r.Context(), in.Text, o)
			out["recoveryKey"] = o.RecoveryKey
		}
	case opUnlock:
		out["text"], err = vault.UnlockText(r.Context(), in.Text, vault.OpenOptions{
			Password: in.Password, Keyfile: in.Keyfile, RecoveryKey: in.RecoveryKey,
		})
	default:
		err = errors.New("unknown operation")
	}
	if err != nil {
		fail(w, http.StatusBadRequest, friendly.Message(err))
		return
	}
	reply(w, out)
}

func strength(pw string) map[string]any {
	s := passwords.Estimate(pw)
	return map[string]any{"score": s.Score, "label": s.Label, "advice": s.Advice}
}

func (s *Server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind   string
		Length int
	}
	if !decode(w, r, &in, maxJSON) {
		return
	}
	var pw string
	switch in.Kind {
	case "random":
		pw = passwords.Random(cmp.Or(in.Length, 20))
	default:
		pw = passwords.Passphrase(cmp.Or(in.Length, 6))
	}
	out := strength(pw)
	out["password"] = pw
	reply(w, out)
}

func (s *Server) handleStrength(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if !decode(w, r, &in, maxJSON) {
		return
	}
	if len(in.Password) > 1024 {
		in.Password = in.Password[:1024]
	}
	reply(w, strength(in.Password))
}

func (s *Server) handleKeyfile(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !decode(w, r, &in, maxJSON) {
		return
	}
	if !filepath.IsAbs(in.Path) {
		fail(w, http.StatusBadRequest, "full file paths are required")
		return
	}
	if err := vault.NewKeyfile(in.Path); err != nil {
		fail(w, http.StatusBadRequest, friendly.Message(err))
		return
	}
	reply(w, map[string]string{"path": in.Path})
}

func (s *Server) handleSelfTest(w http.ResponseWriter, r *http.Request) {
	if err := engine.SelfTest(r.Context()); err != nil {
		reply(w, map[string]any{"ok": false, "error": friendly.Message(err)})
		return
	}
	reply(w, map[string]any{"ok": true})
}

// handleReveal shows a result in the file manager. Only paths that this session
// produced are accepted.
func (s *Server) handleReveal(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !decode(w, r, &in, maxJSON) {
		return
	}
	s.mu.Lock()
	known := s.outputs[in.Path]
	s.mu.Unlock()
	if !known {
		fail(w, http.StatusBadRequest, "that item was not created by MEE216")
		return
	}
	if err := s.reveal(in.Path); err != nil {
		fail(w, http.StatusBadRequest, "no file manager could be opened; the file is at "+in.Path)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

// revealInFileManager selects path in the system's file manager. No shell is
// involved, so file names are never interpreted as commands.
func revealInFileManager(path string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = explorerSelect(path)
	case "darwin":
		c = exec.Command("/usr/bin/open", "-R", path)
	default:
		c = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }() // explorer exits with an error even on success
	return nil
}
