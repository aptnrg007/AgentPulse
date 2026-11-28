// Package server is `agentpulse serve`: the dashboard and its API on the
// loopback interface.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// loopback is the only address anything here listens on.
const loopback = "127.0.0.1"

const (
	shutdownTimeout = 5 * time.Second
	tokenParam      = "token"
)

// Listen listens on the loopback interface. Port 0 picks a free one.
func Listen(port int) (net.Listener, error) {
	l, err := net.Listen("tcp4", net.JoinHostPort(loopback, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("listen on %s:%d: %w", loopback, port, err)
	}
	return l, nil
}

// NewToken returns a random access token.
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func port(l net.Listener) string {
	_, p, _ := net.SplitHostPort(l.Addr().String()) // a TCP listener's address
	return p
}

// URL is the address to open, token included.
func URL(l net.Listener, token string) string {
	return fmt.Sprintf("http://%s/?%s=%s", l.Addr(), tokenParam, token)
}

// localOnly rejects requests addressed to any other name, so that a web page
// cannot reach the server by pointing its own domain at 127.0.0.1.
func localOnly(port string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != loopback+":"+port && r.Host != "localhost:"+port {
			http.Error(w, "unknown host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authenticate requires the token, as a bearer token or as the cookie that
// opening the printed URL sets.
func authenticate(port, token string, next http.Handler) http.Handler {
	// Named by port: cookies are shared between ports of one host.
	cookie := "agentpulse_" + port
	matches := func(v string) bool { return subtle.ConstantTimeCompare([]byte(v), []byte(token)) == 1 }

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")

		if q := r.URL.Query(); r.Method == http.MethodGet && matches(q.Get(tokenParam)) {
			http.SetCookie(w, &http.Cookie{Name: cookie, Value: token, Path: "/",
				HttpOnly: true, SameSite: http.SameSiteStrictMode})
			// Take the token out of the address bar and history.
			q.Del(tokenParam)
			clean := *r.URL
			clean.RawQuery = q.Encode()
			http.Redirect(w, r, clean.RequestURI(), http.StatusSeeOther)
			return
		}
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if c, err := r.Cookie(cookie); (ok && matches(bearer)) || (err == nil && matches(c.Value)) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized: open the URL that `agentpulse serve` printed", http.StatusUnauthorized)
	})
}

// App serves the dashboard and the API behind the token.
func App(l net.Listener, token string, api *API) http.Handler {
	mux := http.NewServeMux()
	api.register(mux)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "AgentPulse is running.\n")
	})
	return localOnly(port(l), authenticate(port(l), token, mux))
}

// Endpoint is one listener and what it serves.
type Endpoint struct {
	Listener net.Listener
	Handler  http.Handler
}

// Run serves the endpoints until ctx ends, then shuts down.
func Run(ctx context.Context, log *slog.Logger, endpoints ...Endpoint) error {
	// Requests get ctx, so that streams end when the server stops.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	failed := make(chan error, len(endpoints))
	servers := make([]*http.Server, len(endpoints))
	for i, e := range endpoints {
		servers[i] = &http.Server{
			Handler:           e.Handler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       2 * time.Minute,
			BaseContext:       func(net.Listener) context.Context { return ctx },
			ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		}
		go func() { failed <- servers[i].Serve(e.Listener) }()
	}

	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
		err = fmt.Errorf("serve: %w", err)
	}
	cancel()

	stop, done := context.WithTimeout(context.Background(), shutdownTimeout)
	defer done()
	for _, s := range servers {
		if shutdownErr := s.Shutdown(stop); shutdownErr != nil {
			err = errors.Join(err, fmt.Errorf("shut down: %w", shutdownErr))
		}
	}
	return err
}
