package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/provider/codex"
	"github.com/aptnrg007/AgentPulse/internal/store"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

var seedTime = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func hook(t *testing.T, db *store.Store, session string, at time.Time, fields string) {
	t.Helper()
	e, err := claude.Normalize([]byte(`{"session_id":"`+session+`","cwd":"/w/shop",`+fields+`}`), at)
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{ScanBytes: 1 << 10})
	if err := db.Ingest(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

// hookWith stores an event with extra provider data.
func hookWith(t *testing.T, db *store.Store, session string, offset int, fields string, data map[string]any) {
	t.Helper()
	e, err := claude.Normalize([]byte(`{"session_id":"`+session+`",`+fields+`}`), seedTime.Add(time.Duration(offset)*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range data {
		e.ProviderData[k] = v
	}
	privacy.Apply(&e, privacy.Policy{})
	if err := db.Ingest(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

// apiServer serves a database with two sessions, one of them with usage.
func apiServer(t *testing.T) (db *store.Store, get func(path string, into any) int, base string) {
	t.Helper()
	home := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	hook(t, db, "aaa", seedTime.Add(-time.Hour), `"hook_event_name":"SessionStart","model":"claude-sonnet-5-5"`)
	hook(t, db, "aaa", seedTime.Add(-59*time.Minute), `"hook_event_name":"UserPromptSubmit","prompt_id":"p","prompt":"x"`)
	hook(t, db, "aaa", seedTime.Add(-58*time.Minute), `"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t","tool_input":{"command":"ls"}`)
	hook(t, db, "old", seedTime.AddDate(0, 0, -30), `"hook_event_name":"Stop"`)
	cost := 0.5
	if err := db.IngestAPIRequests(context.Background(), []usage.APIRequest{{
		RequestID: "r", SessionID: "claude_code:aaa", Time: seedTime.Add(-time.Hour), Model: "claude-sonnet-5-5",
		InputTokens: 1_000_000, ReportedCostUSD: &cost,
	}}); err != nil {
		t.Fatal(err)
	}

	api := &API{DB: db, Home: home, Log: slog.New(slog.DiscardHandler), IdleTimeout: 2 * time.Hour,
		Now: func() time.Time { return seedTime }, Zone: time.UTC, Poll: 5 * time.Millisecond, Heartbeat: 20 * time.Millisecond}
	base, _ = start(t, func(l net.Listener) http.Handler { return App(l, token, api) })

	get = func(path string, into any) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if ct := res.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: content type %q", path, ct)
		}
		if into != nil {
			dec := json.NewDecoder(res.Body)
			if err := dec.Decode(into); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
		}
		return res.StatusCode
	}
	return db, get, base
}

func TestAPI(t *testing.T) {
	_, get, base := apiServer(t)

	var overview map[string]any
	if code := get("/api/overview", &overview); code != 200 {
		t.Fatal(code)
	}
	encoded, _ := json.Marshal(overview)
	for _, want := range []string{
		`"activity":{"errors":0,"prompts":1,"sessions":1,"tools":1}`,
		`"coverage":{"sessions_with_usage":1,"sessions_without_usage":0}`,
		`"reported_estimate_usd":0.5`, `"table_estimate_usd":2`, `"top_tools":[{"count":1,"tool":"Bash"}]`,
	} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("overview lacks %s:\n%s", want, encoded)
		}
	}

	var list struct {
		Sessions []struct{ ID, Status string }
		More     bool
	}
	get("/api/sessions", &list)
	if len(list.Sessions) != 2 || list.Sessions[0].ID != "claude_code:aaa" || list.Sessions[0].Status != "active" || list.More {
		t.Errorf("sessions = %+v", list)
	}
	get("/api/sessions?limit=1", &list)
	if len(list.Sessions) != 1 || !list.More {
		t.Errorf("limited = %+v", list)
	}
	get("/api/sessions?q=OLD", &list)
	if len(list.Sessions) != 1 || list.Sessions[0].Status != "abandoned" {
		t.Errorf("search = %+v", list)
	}

	var detail sessionResponseCheck
	get("/api/sessions/claude_code:aaa", &detail)
	if detail.Session.ID != "claude_code:aaa" || detail.Usage.Total.Requests != 1 {
		t.Errorf("session = %+v", detail)
	}
	var timeline struct{ Rows []event.Row }
	get("/api/sessions/aaa/events", &timeline)
	if len(timeline.Rows) != 3 || timeline.Rows[2].Status != "no result" || timeline.Rows[2].Detail != "ls" {
		t.Errorf("rows = %+v", timeline.Rows)
	}

	var use struct {
		Coverage usage.Coverage
		Report   usage.Report
		Prices   usage.Table
	}
	get("/api/usage?days=0", &use)
	if use.Report.Total.Requests != 1 || use.Coverage.SessionsWithoutUsage != 1 || len(use.Prices) == 0 {
		t.Errorf("usage = %+v %+v", use.Report.Total, use.Coverage)
	}

	for path, want := range map[string]int{
		"/api/sessions/zzz": 404, "/api/sessions/zzz/events": 404, "/api/nope": 404,
		"/api/overview?days=-1": 400, "/api/usage?days=x": 400, "/api/sessions?limit=0": 400,
	} {
		var body errorResponse
		if got := get(path, &body); got != want || body.Error == "" {
			t.Errorf("%s: %d %q, want %d", path, got, body.Error, want)
		}
	}
	res, err := http.Get(base + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token: %d", res.StatusCode)
	}
}

type sessionResponseCheck struct {
	Session struct{ ID string }
	Usage   usage.Report
}

func TestFindingsAPI(t *testing.T) {
	db, get, _ := apiServer(t)
	e, err := claude.Normalize([]byte(`{"session_id":"aaa","hook_event_name":"PreToolUse","tool_name":"Bash",
		"tool_use_id":"f","tool_input":{"command":"x"}}`), seedTime)
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{})
	e.Findings = []event.Finding{
		{Fingerprint: "f1", Rule: "cmd.kubectl_delete", Category: "dangerous_command", Severity: "high", Source: "command", Evidence: "<b>x</b>"},
		{Fingerprint: "f2", Rule: "gone", Category: "secret", Severity: "low", Source: "secret", Evidence: "y"},
	}
	if err := db.Ingest(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	var got findingsResponse
	if code := get("/api/findings", &got); code != 200 || len(got.Findings) != 2 || got.Findings[0].ID != "f1" ||
		got.Remediations["cmd.kubectl_delete"] == "" || got.Remediations["gone"] != "" || got.More {
		t.Errorf("%d %+v", code, got)
	}
	get("/api/findings?severity=low&status=open&session=aaa", &got)
	if len(got.Findings) != 1 || got.Findings[0].ID != "f2" {
		t.Errorf("filtered = %+v", got.Findings)
	}
	get("/api/findings?status=dismissed", &got)
	if got.Findings == nil || len(got.Findings) != 0 {
		t.Errorf("none = %+v", got.Findings)
	}
	for path, want := range map[string]int{"/api/findings?status=x": 400, "/api/findings?severity=x": 400,
		"/api/findings?session=nope": 404} {
		if code := get(path, &errorResponse{}); code != want {
			t.Errorf("%s: %d", path, code)
		}
	}
}

func TestSearchAPI(t *testing.T) {
	_, get, _ := apiServer(t)
	var got searchResponse
	if code := get("/api/search?q=ls&tool=Bash&project=shop&days=1&session=aaa&kind=tool.started", &got); code != 200 ||
		len(got.Matches) != 1 || got.Matches[0].Project != "shop" || len(got.Options.Tools) != 1 || len(got.Kinds) == 0 {
		t.Errorf("%d %+v", code, got)
	}
	get("/api/search?q=nothing-like-this", &got)
	if got.Matches == nil || len(got.Matches) != 0 {
		t.Errorf("%+v", got.Matches)
	}
	for path, want := range map[string]int{"/api/search?kind=x": 400, "/api/search?severity=x": 400,
		"/api/search?days=x": 400, "/api/search?session=nope": 404} {
		if code := get(path, &errorResponse{}); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

func TestExportAndTimelineFindings(t *testing.T) {
	db, get, base := apiServer(t)
	e, err := claude.Normalize([]byte(`{"session_id":"x/../\"y","hook_event_name":"PreToolUse","tool_name":"Bash",
		"tool_use_id":"f","tool_input":{"command":"x"}}`), seedTime)
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{})
	e.Findings = []event.Finding{{Fingerprint: "f1", Rule: "r", Category: "secret", Severity: "high", Source: "secret", Evidence: "e"}}
	if err := db.Ingest(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	var timeline eventsResponse
	get("/api/sessions/aaa/events", &timeline)
	if timeline.Findings == nil || len(timeline.Findings) != 0 {
		t.Errorf("%+v", timeline.Findings)
	}

	fetch := func(path string) *http.Response {
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := fetch("/api/sessions/x/export")
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || strings.Count(string(body), "\n") != 1 || !strings.Contains(string(body), `"f1"`) {
		t.Errorf("%d %q %v", res.StatusCode, body, err)
	}
	if got := res.Header.Get("Content-Disposition"); got != `attachment; filename="claude_code_x_____y.jsonl"` {
		t.Errorf("disposition = %q", got)
	}
	missing := fetch("/api/sessions/nope/export")
	missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Errorf("%d", missing.StatusCode)
	}
}

func TestStream(t *testing.T) {
	db, _, base := apiServer(t)
	open := func(lastID string) (*bufio.Scanner, func()) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatal(res.Status)
		}
		return bufio.NewScanner(res.Body), func() { cancel(); res.Body.Close() }
	}
	next := func(s *bufio.Scanner, prefix string) string {
		for s.Scan() {
			if strings.HasPrefix(s.Text(), prefix) {
				return s.Text()
			}
		}
		t.Fatalf("no %q line: %v", prefix, s.Err())
		return ""
	}

	s, done := open("")
	defer done()
	next(s, "retry:")
	next(s, ": still here")
	// Only what arrives after connecting is sent.
	hook(t, db, "aaa", seedTime, `"hook_event_name":"Notification","notification_type":"idle_prompt"`)
	id := next(s, "id: ")
	if data := next(s, "data: "); !strings.Contains(data, `"kind":"notification"`) {
		t.Errorf("data = %s", data)
	}

	// Reconnecting resumes after the last one seen.
	hook(t, db, "aaa", seedTime.Add(time.Second), `"hook_event_name":"Stop"`)
	again, stop := open(strings.TrimPrefix(id, "id: "))
	defer stop()
	if data := next(again, "data: "); !strings.Contains(data, `"kind":"turn.completed"`) {
		t.Errorf("resumed with %s", data)
	}
}

func TestTypeScriptNamesEveryKey(t *testing.T) {
	source, err := os.ReadFile("../../web/src/types/api.ts")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || typ == reflect.TypeFor[time.Time]() || seen[typ] {
			return
		}
		seen[typ] = true
		for i := range typ.NumField() {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name != "" && !regexp.MustCompile(`\b`+name+`\??:`).Match(source) {
				t.Errorf("%s.%s: %q is not in api.ts", typ.Name(), f.Name, name)
			}
			walk(f.Type)
		}
	}
	for _, v := range []any{overviewResponse{}, sessionsResponse{}, sessionResponse{}, eventsResponse{},
		usageResponse{}, findingsResponse{}, diffResponse{}, searchResponse{}, errorResponse{}, providersResponse{}, workstationResponse{}, settingsResponse{}, agentsResponse{}} {
		walk(reflect.TypeOf(v))
	}
	// store.Session writes itself, so its keys are checked from its output.
	data, err := json.Marshal(store.Session{StartedAt: seedTime, EndedAt: seedTime, ProjectName: "p", ProjectRoot: "/p",
		GitRoot: "/p", GitHeadStart: "a", GitHeadEnd: "b",
		EndReason: "r", Model: "claude-m", Cwd: "/", TranscriptPath: "/t"})
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for name := range keys {
		if !regexp.MustCompile(`\b` + name + `\??:`).Match(source) {
			t.Errorf("session key %q is not in api.ts", name)
		}
	}
}

func TestProvidersEndpoint(t *testing.T) {
	_, get, _ := apiServer(t)
	var got providersResponse
	if code := get("/api/providers", &got); code != 200 || len(got.Providers) == 0 ||
		got.Providers[0].ID != "claude_code" || len(got.Providers[0].Capabilities) != len(provider.CapabilityNames) {
		t.Errorf("%d: %+v", code, got)
	}
}

func TestWorkstationEndpoint(t *testing.T) {
	db, get, _ := apiServer(t)
	var got workstationResponse
	if code := get("/api/workstation", &got); code != 200 || got.Workstation != nil || len(got.Installations) != 0 {
		t.Fatalf("empty: %d %+v", code, got)
	}
	if err := db.SaveWorkstation(context.Background(), store.Workstation{Hostname: "h", OS: "linux", Arch: "amd64"}); err != nil {
		t.Fatal(err)
	}
	if code := get("/api/workstation", &got); code != 200 || got.Workstation == nil || got.Workstation.Hostname != "h" {
		t.Errorf("%d %+v", code, got)
	}
}

// Two agents side by side: filtered, compared, and never given each other's
// numbers.
func TestSeveralAgents(t *testing.T) {
	db, get, _ := apiServer(t)
	reasoning := int64(0)
	if err := db.IngestAPIRequests(context.Background(), []usage.APIRequest{{
		RequestID: "r", SessionID: "codex:zzz", Time: seedTime.Add(-time.Minute), Model: "gpt-6-luna",
		InputTokens: 1_000_000, Source: "hook", ReasoningTokens: &reasoning,
	}}); err != nil {
		t.Fatal(err)
	}
	e, err := codex.Normalize([]byte(`{"session_id":"zzz","hook_event_name":"SessionStart","model":"gpt-6-luna"}`), seedTime.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{})
	if err := db.Ingest(context.Background(), e); err != nil {
		t.Fatal(err)
	}

	var all, claudeOnly, codexOnly usageResponse
	get("/api/usage?days=0", &all)
	get("/api/usage?days=0&provider=claude_code", &claudeOnly)
	get("/api/usage?days=0&provider=codex", &codexOnly)
	// Claude reported 0.5; Codex reports nothing, so its tokens are priced.
	if c := codexOnly.Report.Total; c.Requests != 1 || c.ReportedUSD != 0 || c.Unreported != 1 || c.EstimateUSD != 0.20 { // over 272K input tokens: the long-prompt rate
		t.Errorf("codex = %+v", c)
	}
	if c := claudeOnly.Report.Total; c.Requests != 1 || c.EstimateUSD != 0.5 || c.ReportedUSD != 0.5 {
		t.Errorf("claude = %+v", c)
	}
	if c := all.Report; c.Total.EstimateUSD != 0.7 || len(c.ByProvider) != 2 || c.ByModel[1].Provider != "codex" {
		t.Errorf("all = %+v", c)
	}

	var sessions sessionsResponse
	if get("/api/sessions?provider=codex", &sessions); len(sessions.Sessions) != 1 || sessions.Sessions[0].Provider != "codex" {
		t.Errorf("sessions = %+v", sessions.Sessions)
	}
	var overview overviewResponse
	if get("/api/overview?days=0&provider=codex", &overview); overview.Activity.Sessions != 1 || overview.Usage.Requests != 1 {
		t.Errorf("overview = %+v", overview)
	}
	var agents agentsResponse
	if code := get("/api/agents?days=0", &agents); code != 200 || len(agents.Agents) != 2 {
		t.Fatalf("%d %+v", code, agents)
	}
	if a := agents.Agents[1]; a.Info.ID != "codex" || a.Activity.Sessions != 1 || a.Usage.Requests != 1 || a.Findings != 0 {
		t.Errorf("codex = %+v", a)
	}
	var found searchResponse
	for agent, want := range map[string]string{"codex": "codex:zzz", "claude_code": "claude_code:aaa"} {
		get("/api/search?provider="+agent, &found)
		if len(found.Matches) == 0 {
			t.Errorf("search %s found nothing", agent)
		}
		for _, m := range found.Matches {
			if m.Event.Provider.Name != agent {
				t.Errorf("search %s returned %s, wanted %s", agent, m.Event.SessionID, want)
			}
		}
	}
	if code := get("/api/search?provider=nope", nil); code != 400 {
		t.Errorf("search with an unknown agent: %d", code)
	}
	for _, path := range []string{"/api/usage?provider=nope", "/api/sessions?provider=claude", "/api/overview?provider=x"} {
		if code := get(path, nil); code != 400 {
			t.Errorf("%s: %d", path, code)
		}
	}
}
