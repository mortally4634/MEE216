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

// Command mee216 locks and unlocks files with 16 layers of encryption. Run
// without arguments it opens its window; it also works from the command line.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"golang.org/x/term"

	"mee216/internal/engine"
	"mee216/internal/friendly"
	"mee216/internal/passwords"
	"mee216/internal/vault"
)

// version is set by the release build.
var version = "1.1.0"

const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

const usage = `MEE216 - 16-layer file encryption

Open the window:
  mee216                     (or double-click the program)
  mee216 FILE...             open the window with these files selected

Command line:
  mee216 lock   PATH...      lock files or folders
  mee216 unlock FILE...      unlock .mee216 files
  mee216 verify FILE...      check that locked files are intact
  mee216 passwd FILE...      change the password of locked files
  mee216 info   FILE...      show how a file was locked
  mee216 text lock|unlock    lock or unlock a message read from standard input
  mee216 genpass             suggest a strong passphrase (--random, --length N)
  mee216 keyfile PATH        create a new keyfile
  mee216 selftest            check that this program works correctly
  mee216 app                 open the window (--no-browser, --port N)
  mee216 version

Options for lock, unlock, verify, passwd and text:
  -o, --out DIR              save results in this folder
  --keyfile PATH             also require this keyfile
  --new-keyfile PATH         (passwd) keyfile to require from now on
  --level LEVEL              standard, high or maximum
  --recovery                 (lock, passwd) create a recovery key
  --use-recovery             open with the recovery key instead of the password
  --hide-name                (lock) give the locked file a random name
  --delete-originals         (lock) remove originals after checking the copy
  --password-stdin           read passwords from standard input, one per line

Passwords are typed when asked, never given as arguments, because other
programs can see arguments. There is no way to recover a forgotten password
unless you created a recovery key.
`

type env struct {
	ctx          context.Context
	in           io.Reader
	out, errOut  io.Writer
	terminal     bool
	readPassword func() (string, error)
	openBrowser  func(url string) error
	alert        func(message string)
	params       func(engine.Level) engine.KDFParams
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	e := &env{
		ctx: ctx, in: os.Stdin, out: os.Stdout, errOut: os.Stderr,
		openBrowser: openBrowser, alert: func(string) {}, params: engine.Level.Params,
	}
	if command, rest := classify(os.Args[1:]); !slices.Contains(rest, "--no-browser") && startedAsWindow(command) {
		e.alert = alert // there is no terminal to print problems to
	}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		e.terminal = true
		e.readPassword = func() (string, error) {
			// Ctrl+C during a prompt must not leave the terminal silent.
			state, err := term.GetState(fd)
			if err != nil {
				return "", err
			}
			cancelRestore := context.AfterFunc(ctx, func() {
				_ = term.Restore(fd, state)
				fmt.Fprintln(os.Stderr)
				os.Exit(exitFailed)
			})
			defer cancelRestore()
			b, err := term.ReadPassword(fd)
			return string(b), err
		}
	}
	code := run(e, os.Args[1:])
	stop()
	os.Exit(code)
}

var commands = []string{"app", "lock", "unlock", "verify", "passwd", "info", "text",
	"genpass", "keyfile", "selftest", "version", "help"}

// classify picks the command. Arguments that are existing files, as when files
// are dropped onto the program, open the window.
func classify(args []string) (command string, rest []string) {
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "-psn_") })
	if len(args) == 0 {
		return "app", nil
	}
	switch first := args[0]; {
	case first == "-h" || first == "--help":
		return "help", nil
	case first == "--version":
		return "version", nil
	case slices.Contains(commands, first):
		return first, args[1:]
	default:
		if _, err := os.Stat(first); err == nil {
			return "app", args
		}
		return first, args[1:]
	}
}

type usageError struct{ message string }

func (u usageError) Error() string { return u.message }

var errReported = errors.New("some items failed")

func run(e *env, args []string) int {
	command, rest := classify(args)
	c := &cli{env: e, command: command, stdin: bufio.NewReader(e.in)}
	err := c.parse(rest)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(e.out, usage)
		return exitOK
	}
	if err == nil {
		err = c.dispatch()
	}
	var u usageError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &u):
		fmt.Fprintf(e.errOut, "%s\nRun \"mee216 help\" to see how to use MEE216.\n", u.message)
		return exitUsage
	case !errors.Is(err, errReported):
		fmt.Fprintln(e.errOut, printable(friendly.Message(err)))
	}
	return exitFailed
}

type cli struct {
	*env
	command string
	args    []string
	stdin   *bufio.Reader

	out, keyfile, newKeyfile, level          string
	recovery, useRecovery, hideName, delete_ bool
	passwordStdin, noBrowser, random         bool
	port, length                             int
}

// parse accepts options before, between and after file names.
func (c *cli) parse(args []string) error {
	f := flag.NewFlagSet(c.command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	locking := slices.Contains([]string{"lock", "unlock", "verify", "passwd", "text"}, c.command)
	switch {
	case locking:
		f.StringVar(&c.out, "o", "", "")
		f.StringVar(&c.out, "out", "", "")
		f.StringVar(&c.keyfile, "keyfile", "", "")
		f.StringVar(&c.newKeyfile, "new-keyfile", "", "")
		f.StringVar(&c.level, "level", "standard", "")
		f.BoolVar(&c.recovery, "recovery", false, "")
		f.BoolVar(&c.useRecovery, "use-recovery", false, "")
		f.BoolVar(&c.hideName, "hide-name", false, "")
		f.BoolVar(&c.delete_, "delete-originals", false, "")
		f.BoolVar(&c.passwordStdin, "password-stdin", false, "")
	case c.command == "app":
		f.BoolVar(&c.noBrowser, "no-browser", false, "")
		f.IntVar(&c.port, "port", 0, "")
	case c.command == "genpass":
		f.BoolVar(&c.random, "random", false, "")
		f.IntVar(&c.length, "length", 0, "")
	}
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return usageError{err.Error()}
		}
		rest := f.Args()
		if len(rest) == 0 {
			return nil
		}
		// "--" ends the options, for file names that start with a dash.
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			c.args = append(c.args, rest...)
			return nil
		}
		c.args = append(c.args, rest[0])
		args = rest[1:]
	}
}

func (c *cli) levelParams() (engine.KDFParams, error) {
	levels := map[string]engine.Level{
		"": engine.LevelStandard, "standard": engine.LevelStandard,
		"high": engine.LevelHigh, "maximum": engine.LevelMaximum,
	}
	l, ok := levels[strings.ToLower(c.level)]
	if !ok {
		return engine.KDFParams{}, usageError{"--level must be standard, high or maximum"}
	}
	return c.params(l), nil
}

func (c *cli) dispatch() error {
	needFiles := func() error {
		if len(c.args) == 0 {
			return usageError{"Say which files to use."}
		}
		return nil
	}
	switch c.command {
	case "app":
		return c.app()
	case "lock", "unlock", "verify", "passwd":
		if err := needFiles(); err != nil {
			return err
		}
		return c.files()
	case "info":
		if err := needFiles(); err != nil {
			return err
		}
		return c.info()
	case "text":
		return c.text()
	case "genpass":
		if c.random {
			fmt.Fprintln(c.env.out, passwords.Random(orDefault(c.length, 20)))
		} else {
			fmt.Fprintln(c.env.out, passwords.Passphrase(orDefault(c.length, 6)))
		}
		return nil
	case "keyfile":
		if len(c.args) != 1 {
			return usageError{"Give one path for the new keyfile."}
		}
		if err := vault.NewKeyfile(c.args[0]); err != nil {
			return err
		}
		fmt.Fprintf(c.env.out, "Keyfile created: %s\nKeep a copy somewhere safe. Without it, files that require it cannot be opened.\n", c.args[0])
		return nil
	case "selftest":
		if err := engine.SelfTest(c.ctx); err != nil {
			return fmt.Errorf("self-test FAILED, do not use this copy: %w", err)
		}
		fmt.Fprintln(c.env.out, "Self-test passed.")
		return nil
	case "version":
		fmt.Fprintf(c.env.out, "MEE216 %s (%d layers, file format 1)\n", version, engine.Layers)
		return nil
	case "help":
		fmt.Fprint(c.env.out, usage)
		return nil
	}
	return usageError{fmt.Sprintf("Unknown command %q.", c.command)}
}

func orDefault(n, d int) int {
	if n == 0 {
		return d
	}
	return n
}

func (c *cli) line() (string, error) {
	s, err := c.stdin.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && s != "") {
		return "", fmt.Errorf("a password was expected on standard input: %w", io.ErrUnexpectedEOF)
	}
	return strings.TrimRight(s, "\r\n"), nil
}

// secret obtains a password or recovery key without showing it.
func (c *cli) secret(prompt string, confirm bool) (string, error) {
	if c.passwordStdin {
		return c.line()
	}
	if !c.terminal {
		return "", errors.New("no terminal to type a password into; use --password-stdin")
	}
	ask := func(p string) (string, error) {
		fmt.Fprintf(c.errOut, "%s: ", p)
		s, err := c.readPassword()
		fmt.Fprintln(c.errOut)
		return s, err
	}
	s, err := ask(prompt)
	if err != nil || !confirm {
		return s, err
	}
	again, err := ask("Type it again")
	if err != nil {
		return "", err
	}
	if again != s {
		return "", errors.New("the two entries do not match; nothing was changed")
	}
	return s, nil
}

func (c *cli) openOptions() (vault.OpenOptions, error) {
	o := vault.OpenOptions{Keyfile: c.keyfile, DestDir: c.out}
	var err error
	if c.useRecovery {
		o.RecoveryKey, err = c.secret("Recovery key", false)
		if err == nil && o.RecoveryKey == "" {
			err = engine.ErrBadRecoveryKey
		}
	} else {
		o.Password, err = c.secret("Password", false)
		if err == nil && o.Password == "" {
			err = engine.ErrPasswordRequired
		}
	}
	return o, err
}

func (c *cli) lockOptions(prompt, keyfile string) (vault.LockOptions, error) {
	o := vault.LockOptions{Keyfile: keyfile, DestDir: c.out, HideName: c.hideName, DeleteOriginal: c.delete_}
	var err error
	if o.Params, err = c.levelParams(); err != nil {
		return o, err
	}
	if o.Password, err = c.secret(prompt, true); err != nil {
		return o, err
	}
	if o.Password == "" {
		return o, engine.ErrPasswordRequired
	}
	if s := passwords.Estimate(o.Password); s.Score < 2 {
		fmt.Fprintf(c.errOut, "Warning: that password is %s. %s\n", strings.ToLower(s.Label), s.Advice)
	}
	if c.recovery {
		o.RecoveryKey, err = engine.NewRecoveryKey()
	}
	return o, err
}

func (c *cli) showRecoveryKey(key string) {
	if key == "" {
		return
	}
	fmt.Fprintf(c.env.out, "\nRecovery key (shown only once):\n\n  %s\n\n"+
		"Write it down and keep it somewhere safe and private. Anyone who has it can\n"+
		"open these files, and it is the only way in if you forget the password.\n", key)
}

func (c *cli) files() error {
	// Reject bad options before asking for anything.
	if _, err := c.levelParams(); err != nil {
		return err
	}
	var open vault.OpenOptions
	var lock vault.LockOptions
	var err error
	if c.command != "lock" {
		if open, err = c.openOptions(); err != nil {
			return err
		}
	}
	switch c.command {
	case "lock":
		lock, err = c.lockOptions("Password", c.keyfile)
	case "passwd":
		lock, err = c.lockOptions("New password", c.newKeyfile)
	}
	if err != nil {
		return err
	}

	succeeded, failed := 0, false
	for _, path := range c.args {
		if err = c.one(path, open, lock); err != nil {
			if errors.Is(err, context.Canceled) {
				break
			}
			fmt.Fprintln(c.errOut, printable(path+": "+friendly.Message(err)))
			failed = true
			continue
		}
		succeeded++
	}
	if succeeded > 0 {
		c.showRecoveryKey(lock.RecoveryKey)
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if failed {
		return errReported
	}
	return nil
}

// progress draws a percentage when someone is watching.
func (c *cli) progress() (vault.Progress, func()) {
	if !c.terminal {
		return nil, func() {}
	}
	last := int64(-1)
	return func(done, total int64, _ string) {
			if total <= 0 {
				return
			}
			if pct := done * 100 / total; pct != last {
				last = pct
				fmt.Fprintf(c.errOut, "\r  %3d%%", pct)
			}
		}, func() {
			if last >= 0 {
				fmt.Fprint(c.errOut, "\r      \r")
			}
		}
}

func (c *cli) one(path string, open vault.OpenOptions, lock vault.LockOptions) error {
	report, clearLine := c.progress()
	defer clearLine()
	open.Progress, lock.Progress = report, report
	say := func(format string, a ...any) {
		clearLine()
		fmt.Fprintln(c.env.out, printable(fmt.Sprintf(format, a...)))
	}
	switch c.command {
	case "lock":
		res, err := vault.Lock(c.ctx, path, lock)
		if err != nil {
			return err
		}
		say("Locked: %s", res.Output)
		for _, s := range res.Skipped {
			fmt.Fprintln(c.errOut, "Not included (a link or special file): "+printable(s))
		}
		if res.OriginalDeleted {
			say("Original removed: %s", path)
		}
		if res.Warning != "" {
			fmt.Fprintf(c.errOut, "Warning: %s.\n", res.Warning)
		}
	case "unlock":
		res, err := vault.Unlock(c.ctx, path, open)
		if err != nil {
			return err
		}
		say("Unlocked: %s", res.Output)
	case "verify":
		s, err := vault.Verify(c.ctx, path, open)
		if err != nil {
			return err
		}
		say("Intact: %s (%q, %d file(s), %d bytes)", path, s.Name, s.Files, s.Bytes)
	case "passwd":
		if err := vault.ChangePassword(c.ctx, path, open, lock); err != nil {
			return err
		}
		say("Password changed: %s", path)
	}
	return nil
}

func (c *cli) info() error {
	yes := map[bool]string{true: "yes", false: "no"}
	failed := false
	for _, path := range c.args {
		info, err := vault.Inspect(path)
		if err != nil {
			fmt.Fprintf(c.errOut, "%s: %s\n", path, friendly.Message(err))
			failed = true
			continue
		}
		fmt.Fprintf(c.env.out, "%s\n  Format version:  %d\n  Layers:          %d\n"+
			"  Password work:   Argon2id, %d MiB, %d passes, %d threads\n"+
			"  Keyfile needed:  %s\n  Recovery key:    %s\n",
			path, info.Version, engine.Layers, info.Params.MemoryKiB/1024, info.Params.Time,
			info.Params.Threads, yes[info.NeedsKeyfile], yes[info.HasRecovery])
	}
	if failed {
		return errReported
	}
	return nil
}

// text locks or unlocks a message. The message comes from standard input, after
// the password line when --password-stdin is used.
func (c *cli) text() error {
	if len(c.args) != 1 || (c.args[0] != "lock" && c.args[0] != "unlock") {
		return usageError{`Use "mee216 text lock" or "mee216 text unlock".`}
	}
	if !c.passwordStdin && !c.terminal {
		return errors.New("use --password-stdin and give the password on the first line")
	}
	var open vault.OpenOptions
	var lock vault.LockOptions
	var err error
	if c.args[0] == "lock" {
		lock, err = c.lockOptions("Password", c.keyfile)
	} else {
		open, err = c.openOptions()
	}
	if err != nil {
		return err
	}
	if c.terminal && !c.passwordStdin {
		end := "Ctrl+D"
		if os.PathSeparator == '\\' {
			end = "Ctrl+Z then Enter"
		}
		fmt.Fprintf(c.errOut, "Type or paste the message, then press %s on an empty line.\n", end)
	}
	input, err := io.ReadAll(io.LimitReader(c.stdin, 9<<20))
	if err != nil {
		return err
	}
	if c.args[0] == "lock" {
		message := strings.TrimSuffix(strings.TrimSuffix(string(input), "\n"), "\r")
		locked, err := vault.LockText(c.ctx, message, lock)
		if err != nil {
			return err
		}
		fmt.Fprint(c.env.out, locked)
		if lock.RecoveryKey != "" { // keep it out of the message itself
			fmt.Fprintf(c.errOut, "Recovery key (shown only once): %s\n", lock.RecoveryKey)
		}
		return nil
	}
	message, err := vault.UnlockText(c.ctx, string(input), open)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.env.out, message)
	return nil
}

// printable replaces control characters, so that a file name from a stranger
// cannot send commands to the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

// windowOnly reports whether the program was started just to show its window,
// given how many processes share its console (itself included).
func windowOnly(consoleProcesses int, command string) bool {
	return command == "app" && consoleProcesses <= 1
}
