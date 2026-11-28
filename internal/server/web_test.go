package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDashboardFiles(t *testing.T) {
	built := fstest.MapFS{
		"index.html":    {Data: []byte("<title>AgentPulse</title>")},
		"assets/app.js": {Data: []byte("js")},
	}
	for _, tt := range []struct {
		name, path, want string
		files            fstest.MapFS
		status           int
	}{
		{"index", "/", "<title>", built, 200},
		{"asset", "/assets/app.js", "js", built, 200},
		{"missing", "/nope", "", built, 404},
		{"traversal", "/../server.go", "", built, 404},
		{"not built", "/", "was not built", fstest.MapFS{".keep": {}}, 200},
		{"not built asset", "/assets/app.js", "", fstest.MapFS{".keep": {}}, 404},
	} {
		w := httptest.NewRecorder()
		dashboardFrom(tt.files).ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
			t.Errorf("%s: %d %q", tt.name, w.Code, w.Body)
		}
	}
}
