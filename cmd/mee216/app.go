package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"mee216/internal/app"
	"mee216/internal/friendly"
)

// downloads is where results of dropped files are saved.
func downloads() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(home, "Downloads")
	if st, err := os.Stat(d); err == nil && st.IsDir() {
		return d, nil
	}
	return home, nil
}

// app runs the window until the user quits, presses Ctrl+C, or leaves it idle.
func (c *cli) app() (err error) {
	// A build without a console must still say why it could not start.
	defer func() {
		if err != nil && !c.noBrowser {
			c.alert(friendly.Message(err))
		}
	}()
	dir, err := downloads()
	if err != nil {
		return err
	}
	// Loopback only: the window is never reachable from the network.
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port)))
	if err != nil {
		return fmt.Errorf("the window could not be started: %w", err)
	}
	server, err := app.New(app.Options{Host: listener.Addr().String(), DefaultDir: dir, Version: version})
	if err != nil {
		listener.Close()
		return err
	}
	defer server.Close()
	web := &http.Server{Handler: server, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	serveErr := make(chan error, 1)
	go func() { serveErr <- web.Serve(listener) }()

	link := server.LaunchURL()
	for _, path := range c.args {
		if abs, err := filepath.Abs(path); err == nil {
			link += "&open=" + url.QueryEscape(abs)
		}
	}
	opened := false
	if !c.noBrowser {
		opened = c.openBrowser(link) == nil
	}
	if opened {
		fmt.Fprintf(c.env.out, "MEE216 is open in your browser.\nUse Quit in the window, or press Ctrl+C here, to stop.\n")
	} else {
		message := "Open this address in your browser to use MEE216 (it works once):\n\n" + link
		fmt.Fprintf(c.env.out, "%s\n\nPress Ctrl+C to stop.\n", message)
		if !c.noBrowser {
			c.alert(message)
		}
	}

	select {
	case <-server.Done():
	case <-c.ctx.Done():
	case err := <-serveErr:
		return err
	}
	// Stop running work first, so that nothing waits on it below.
	server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := web.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
