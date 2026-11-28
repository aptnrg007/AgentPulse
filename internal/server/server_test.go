package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

const token = "s3ss10n-token"

// start runs endpoints built for a fresh listener and returns its base URL.
func start(t *testing.T, handler func(net.Listener) http.Handler) (base string, stop func() error) {
	t.Helper()
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, slog.New(slog.DiscardHandler), Endpoint{l, handler(l)}) }()
	stopped := false
	stop = func() error {
		cancel()
		if stopped {
			return nil
		}
		stopped = true
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("did not shut down")
			return nil
		}
	}
	t.Cleanup(func() { _ = stop() })
	return "http://" + l.Addr().String(), stop
}

func appHandler(l net.Listener) http.Handler {
	return App(l, token, &API{Log: slog.New(slog.DiscardHandler)})
}

func TestListenIsLoopbackOnly(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if ip := l.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Errorf("listening on %v", ip)
	}
}

func TestAuthentication(t *testing.T) {
	base, _ := start(t, appHandler)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tests := []struct {
		name, path, bearer, host string
		status                   int
	}{
		{"nothing", "/", "", "", 401},
		{"wrong query token", "/?token=nope", "", "", 401},
		{"wrong bearer", "/", "nope", "", 401},
		{"empty bearer", "/", " ", "", 401},
		{"bearer", "/", token, "", 200},
		{"query token redirects", "/?token=" + token, "", "", 303},
		{"localhost", "/", token, "localhost:PORT", 200},
		{"foreign host", "/", token, "evil.example:PORT", 403},
		{"foreign host with the url token", "/?token=" + token, "", "evil.example", 403},
		{"unknown path", "/nope", token, "", 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, base+tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tt.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tt.bearer)
			}
			if tt.host != "" {
				req.Host = strings.Replace(tt.host, "PORT", req.URL.Port(), 1)
			}
			res, err := noRedirect.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != tt.status {
				t.Errorf("status = %d, want %d", res.StatusCode, tt.status)
			}
		})
	}
}

func TestOpeningTheURLSetsACookie(t *testing.T) {
	base, _ := start(t, appHandler)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	for _, url := range []string{base + "/?token=" + token, base + "/"} {
		res, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || res.Request.URL.RawQuery != "" || !strings.Contains(string(body), "AgentPulse") {
			t.Fatalf("%s: %d %s %q", url, res.StatusCode, res.Request.URL, body)
		}
		if res.Header.Get("Content-Security-Policy") == "" {
			t.Error("no content security policy")
		}
	}
}

func TestRunShutsDownEvenWithAnOpenStream(t *testing.T) {
	entered := make(chan struct{})
	base, stop := start(t, func(net.Listener) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			close(entered)
			<-r.Context().Done()
		})
	})
	res, err := http.Get(base)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	<-entered
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestNewTokenIsRandom(t *testing.T) {
	a, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewToken()
	if err != nil || a == b || len(a) != 48 {
		t.Errorf("%q %q %v", a, b, err)
	}
}
