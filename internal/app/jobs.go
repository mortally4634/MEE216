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
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"mee216/internal/engine"
	"mee216/internal/friendly"
	"mee216/internal/vault"
)

const (
	opLock   = "lock"
	opUnlock = "unlock"
	opVerify = "verify"
	opPasswd = "passwd"

	stateWaiting   = "waiting" // for a dropped file to arrive
	stateRunning   = "running"
	stateDone      = "done"
	stateError     = "error"
	stateCancelled = "cancelled"

	maxItems = 1000
	keptJobs = 50
)

type upload struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type jobRequest struct {
	Op             string   `json:"op"`
	Paths          []string `json:"paths"`
	Upload         *upload  `json:"upload"`
	Password       string   `json:"password"`
	Keyfile        string   `json:"keyfile"`
	RecoveryKey    string   `json:"recoveryKey"`
	NewPassword    string   `json:"newPassword"`
	NewKeyfile     string   `json:"newKeyfile"`
	Level          int      `json:"level"`
	Dest           string   `json:"dest"`
	HideName       bool     `json:"hideName"`
	DeleteOriginal bool     `json:"deleteOriginal"`
	WantRecovery   bool     `json:"wantRecovery"`
	// NewRecoveryKey continues a batch: the key an earlier job of it returned.
	NewRecoveryKey string `json:"newRecoveryKey"`
}

type itemResult struct {
	Input           string         `json:"input"`
	Output          string         `json:"output,omitempty"`
	Error           string         `json:"error,omitempty"`
	Skipped         []string       `json:"skipped,omitempty"`
	OriginalDeleted bool           `json:"originalDeleted,omitempty"`
	Warning         string         `json:"warning,omitempty"`
	Summary         *vault.Summary `json:"summary,omitempty"`
}

type jobStatus struct {
	ID          string       `json:"id"`
	Op          string       `json:"op"`
	State       string       `json:"state"`
	Done        int64        `json:"done"`
	Total       int64        `json:"total"`
	Current     string       `json:"current"`
	Index       int          `json:"index"`
	Count       int          `json:"count"`
	Items       []itemResult `json:"items"`
	RecoveryKey string       `json:"recoveryKey,omitempty"`
}

type job struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	status   jobStatus
	req      jobRequest // holds passwords; cleared when the job ends
	recovery string     // new recovery key, shown once something was locked with it
}

func (j *job) snapshot() jobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.status
	s.Items = append([]itemResult{}, j.status.Items...)
	return s
}

func (j *job) progress(done, total int64, current string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Done, j.status.Total = done, total
	if current != "" {
		j.status.Current = current
	}
}

// claim moves a job from one state to another, if it is in the first.
func (j *job) claim(from, to string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.State != from {
		return false
	}
	j.status.State = to
	if to != stateRunning {
		j.req = jobRequest{}
	}
	return true
}

func (r *jobRequest) validate(defaultDir string) error {
	switch r.Op {
	case opLock, opUnlock, opVerify, opPasswd:
	default:
		return errors.New("unknown operation")
	}
	if (len(r.Paths) == 0) == (r.Upload == nil) {
		return errors.New("choose what to work on")
	}
	if len(r.Paths) > maxItems {
		return errors.New("too many items at once; lock a folder instead")
	}
	for _, p := range append([]string{r.Keyfile, r.NewKeyfile, r.Dest}, r.Paths...) {
		if p != "" && !filepath.IsAbs(p) {
			return errors.New("full file paths are required")
		}
	}
	for _, p := range r.Paths {
		if p == "" {
			return errors.New("full file paths are required")
		}
	}
	opening := r.Op != opLock
	if r.Password == "" && !(opening && r.RecoveryKey != "") {
		return engine.ErrPasswordRequired
	}
	if r.Op == opPasswd {
		if r.NewPassword == "" {
			return errors.New("enter the new password")
		}
		if r.Upload != nil {
			return errors.New("choose the file with Browse to change its password")
		}
	}
	if r.NewRecoveryKey != "" {
		if err := engine.CheckRecoveryKey(r.NewRecoveryKey); err != nil {
			return err
		}
	}
	if u := r.Upload; u != nil {
		if u.Name == "" || u.Size < 0 {
			return errors.New("the dropped file could not be read")
		}
		if r.Dest == "" {
			r.Dest = defaultDir
		}
		r.DeleteOriginal = false // the original is not ours to find
	}
	return nil
}

func (s *Server) handleStartJob(w http.ResponseWriter, r *http.Request) {
	var req jobRequest
	if !decode(w, r, &req, maxJSON) {
		return
	}
	if err := req.validate(s.defaultDir); err != nil {
		fail(w, http.StatusBadRequest, friendly.Message(err))
		return
	}
	var recovery string
	if req.WantRecovery && (req.Op == opLock || req.Op == opPasswd) {
		if recovery = req.NewRecoveryKey; recovery == "" {
			var err error
			if recovery, err = engine.NewRecoveryKey(); err != nil {
				fail(w, http.StatusInternalServerError, friendly.Message(err))
				return
			}
		}
	}

	ctx, cancel := context.WithCancel(s.ctx)
	j := &job{ctx: ctx, cancel: cancel, req: req, recovery: recovery}
	j.status = jobStatus{Op: req.Op, State: stateWaiting, Count: max(len(req.Paths), 1)}
	if req.Upload != nil {
		j.status.Total = req.Upload.Size
		j.status.Current = req.Upload.Name
	} else {
		j.status.State = stateRunning
	}

	var end func()
	if req.Upload == nil {
		var ok bool
		if end, ok = s.begin(); !ok {
			cancel()
			fail(w, http.StatusServiceUnavailable, "MEE216 is closing")
			return
		}
	}
	s.mu.Lock()
	s.nextJob++
	j.status.ID = strconv.Itoa(s.nextJob)
	s.jobs[j.status.ID] = j
	// Forget old finished jobs.
	if old := s.jobs[strconv.Itoa(s.nextJob-keptJobs)]; old != nil {
		if st := old.snapshot().State; st != stateRunning {
			old.cancel()
			delete(s.jobs, old.status.ID)
		}
	}
	s.mu.Unlock()

	snapshot := j.snapshot()
	if end != nil {
		go func() {
			defer end()
			defer j.cancel()
			s.run(j, nil)
		}()
	}
	reply(w, snapshot)
}

func (s *Server) findJob(w http.ResponseWriter, r *http.Request) *job {
	s.mu.Lock()
	j := s.jobs[r.PathValue("id")]
	s.mu.Unlock()
	if j == nil {
		fail(w, http.StatusNotFound, "that task no longer exists")
	}
	return j
}

func (s *Server) handleJobStatus(w http.ResponseWriter, r *http.Request) {
	if j := s.findJob(w, r); j != nil {
		reply(w, j.snapshot())
	}
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	j := s.findJob(w, r)
	if j == nil {
		return
	}
	j.cancel()
	j.claim(stateWaiting, stateCancelled)
	reply(w, j.snapshot())
}

// handleUpload receives a dropped file and processes it as it arrives.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	j := s.findJob(w, r)
	if j == nil {
		return
	}
	end, ok := s.begin()
	if !ok {
		fail(w, http.StatusServiceUnavailable, "MEE216 is closing")
		return
	}
	defer end()
	if !j.claim(stateWaiting, stateRunning) {
		fail(w, http.StatusConflict, "that task has already started")
		return
	}
	// Cancelling must also interrupt a read that is waiting for data. This must
	// only happen for a real cancellation: a deadline set on a healthy
	// connection would spoil the next request that reuses it.
	control := http.NewResponseController(w)
	interrupted := make(chan struct{})
	stop := context.AfterFunc(j.ctx, func() {
		defer close(interrupted)
		_ = control.SetReadDeadline(time.Now())
	})
	defer context.AfterFunc(r.Context(), j.cancel)()
	defer j.cancel() // runs after the interrupt has been disarmed below

	s.run(j, r.Body)
	if stop() {
		// Take in the rest, so that the browser receives our answer cleanly.
		_, _ = io.Copy(io.Discard, r.Body)
	} else {
		<-interrupted // the response writer must not be used after we return
		w.Header().Set("Connection", "close")
	}
	reply(w, j.snapshot())
}

// run performs a job. body is the dropped file, or nil when working on paths.
// The caller releases the job's context afterwards.
func (s *Server) run(j *job, body io.Reader) {
	j.mu.Lock()
	req := j.req
	j.mu.Unlock()
	inputs := req.Paths
	if req.Upload != nil {
		inputs = []string{req.Upload.Name}
	}

	select {
	case s.heavy <- struct{}{}:
		defer func() { <-s.heavy }()
	case <-j.ctx.Done():
	}

	failed := false
	for i, input := range inputs {
		if j.ctx.Err() != nil {
			break
		}
		j.mu.Lock()
		j.status.Index, j.status.Current = i, input
		j.status.Done, j.status.Total = 0, 0
		j.mu.Unlock()

		res, err := s.runItem(j, req, input, body)
		res.Input = input
		if err != nil {
			if errors.Is(err, context.Canceled) || j.ctx.Err() != nil {
				break
			}
			res.Error = friendly.Message(err)
			failed = true
		}
		if res.Output != "" {
			s.mu.Lock()
			s.outputs[res.Output] = true
			s.mu.Unlock()
		}
		j.mu.Lock()
		j.status.Items = append(j.status.Items, res)
		if err == nil {
			j.status.RecoveryKey = j.recovery
		}
		j.mu.Unlock()
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case len(j.status.Items) < len(inputs) && j.ctx.Err() != nil:
		j.status.State = stateCancelled
	case failed:
		j.status.State = stateError
	default:
		j.status.State = stateDone
	}
	j.req, j.recovery = jobRequest{}, ""
}

func (s *Server) runItem(j *job, req jobRequest, input string, body io.Reader) (itemResult, error) {
	var res itemResult
	lock := vault.LockOptions{
		Password: req.Password, Keyfile: req.Keyfile, RecoveryKey: j.recovery, DestDir: req.Dest,
		Params: s.params(engine.Level(req.Level)), HideName: req.HideName,
		DeleteOriginal: req.DeleteOriginal, Progress: j.progress,
	}
	open := vault.OpenOptions{
		Password: req.Password, Keyfile: req.Keyfile, RecoveryKey: req.RecoveryKey,
		DestDir: req.Dest, Progress: j.progress,
	}
	var out vault.Result
	var err error
	switch req.Op {
	case opLock:
		if req.Upload != nil {
			out, err = vault.LockStream(j.ctx, req.Upload.Name, req.Upload.Size, body, lock)
		} else {
			out, err = vault.Lock(j.ctx, input, lock)
		}
	case opUnlock:
		if req.Upload != nil {
			out, err = vault.UnlockStream(j.ctx, body, req.Upload.Size, open)
		} else {
			out, err = vault.Unlock(j.ctx, input, open)
		}
	case opVerify:
		var sum vault.Summary
		if req.Upload != nil {
			sum, err = vault.VerifyStream(j.ctx, body, req.Upload.Size, open)
		} else {
			sum, err = vault.Verify(j.ctx, input, open)
		}
		if err == nil {
			res.Summary = &sum
		}
	case opPasswd:
		lock.Password, lock.Keyfile = req.NewPassword, req.NewKeyfile
		if err = vault.ChangePassword(j.ctx, input, open, lock); err == nil {
			out.Output = input
		}
	}
	res.Output, res.Skipped = out.Output, out.Skipped
	res.OriginalDeleted, res.Warning = out.OriginalDeleted, out.Warning
	return res, err
}
