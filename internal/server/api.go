package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/security"
	"github.com/aptnrg007/AgentPulse/internal/store"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// API is what the JSON endpoints read.
type API struct {
	DB   *store.Store
	Home string // where the pricing override lives
	Log  *slog.Logger
	// IdleTimeout decides which unfinished sessions are abandoned.
	IdleTimeout time.Duration
	// Now and Zone default to the clock and local time.
	Now  func() time.Time
	Zone *time.Location
	// Poll is how often the event stream looks for new events.
	Poll, Heartbeat time.Duration
}

const (
	defaultDays     = 7
	maxDays         = 3650
	defaultSessions = 100
	maxSessions     = 1000
	recentSessions  = 8
	topTools        = 8
	streamBatch     = 100
)

// The responses. web/src/types/api.ts mirrors them.
type (
	overviewResponse struct {
		Days     int               `json:"days"`
		Activity store.Activity    `json:"activity"`
		Usage    usage.Totals      `json:"usage"`
		Coverage usage.Coverage    `json:"coverage"`
		ByDay    []usage.Group     `json:"by_day"`
		TopTools []store.ToolCount `json:"top_tools"`
		Recent   []store.Session   `json:"recent"`
	}
	sessionsResponse struct {
		Sessions []store.Session `json:"sessions"`
		// More says the limit cut the list short.
		More bool `json:"more"`
	}
	sessionResponse struct {
		Session store.Session `json:"session"`
		Usage   usage.Report  `json:"usage"`
	}
	eventsResponse struct {
		Rows []event.Row `json:"rows"`
		// Findings are listed by the event they were raised on.
		Findings map[string][]store.Finding `json:"findings"`
	}
	usageResponse struct {
		Days     int            `json:"days"`
		Report   usage.Report   `json:"report"`
		Coverage usage.Coverage `json:"coverage"`
		Prices   usage.Table    `json:"prices"`
		// PriceWarning is set when the user's pricing.json could not be used.
		PriceWarning string `json:"price_warning,omitempty"`
	}
	findingsResponse struct {
		Findings []store.Finding `json:"findings"`
		// More says the limit cut the list short.
		More bool `json:"more"`
		// Remediations gives each listed rule's advice, by rule ID.
		Remediations map[string]string `json:"remediations"`
	}
	searchResponse struct {
		Matches []store.Match `json:"matches"`
		// More says the limit cut the list short.
		More    bool                `json:"more"`
		Options store.SearchOptions `json:"options"`
		Kinds   []event.Kind        `json:"kinds"`
	}
	workstationResponse struct {
		// Workstation is null until something has been installed.
		Workstation   *store.Workstation   `json:"workstation"`
		Installations []store.Installation `json:"installations"`
	}
	agentSummary struct {
		Info     provider.Info  `json:"info"`
		Activity store.Activity `json:"activity"`
		Usage    usage.Totals   `json:"usage"`
		Findings int            `json:"findings"`
	}
	agentsResponse struct {
		Days   int            `json:"days"`
		Agents []agentSummary `json:"agents"`
	}
	providersResponse struct {
		Providers []provider.Info `json:"providers"`
	}
	errorResponse struct {
		Error string `json:"error"`
	}
)

func (a *API) workstation(r *http.Request) (any, error) {
	var out workstationResponse
	var err error
	if out.Workstation, err = a.DB.Workstation(r.Context()); err != nil {
		return nil, err
	}
	out.Installations, err = a.DB.Installations(r.Context())
	return out, err
}

// providerParam reads ?provider=, an agent's ID; "" means all.
func providerParam(r *http.Request) (string, error) {
	v := r.URL.Query().Get("provider")
	if v == "" || slices.ContainsFunc(registry.All(), func(p provider.Provider) bool { return p.ID() == v }) {
		return v, nil
	}
	return "", badRequest("unknown provider")
}

// agents compares what each agent did over a period. What an agent does not
// report is left to its capabilities to say, never shown as nothing.
func (a *API) agents(r *http.Request) (any, error) {
	days, since, err := a.period(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	report, _, _, err := a.report(ctx, since, "", "")
	if err != nil {
		return nil, err
	}
	findings, err := a.DB.FindingCounts(ctx, since)
	if err != nil {
		return nil, err
	}
	out := agentsResponse{Days: days, Agents: []agentSummary{}}
	for _, p := range registry.All() {
		s := agentSummary{Info: provider.Describe(p), Findings: findings[p.ID()]}
		if s.Activity, err = a.DB.Activity(ctx, since, p.ID()); err != nil {
			return nil, err
		}
		for _, g := range report.ByProvider {
			if g.Key == p.ID() {
				s.Usage = g.Totals
			}
		}
		out.Agents = append(out.Agents, s)
	}
	return out, nil
}

// providers is what each supported agent reports.
func providers() providersResponse {
	var out providersResponse
	for _, p := range registry.All() {
		out.Providers = append(out.Providers, provider.Describe(p))
	}
	return out
}

// badRequest is an error that is the caller's to fix.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *API) zone() *time.Location {
	if a.Zone != nil {
		return a.Zone
	}
	return time.Local
}

func (a *API) register(mux *http.ServeMux) {
	handle := func(pattern string, f func(*http.Request) (any, error)) {
		mux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := f(r)
			status := http.StatusOK
			var bad badRequest
			switch {
			case err == nil:
			case errors.As(err, &bad), errors.Is(err, store.ErrAmbiguous):
				status, v = http.StatusBadRequest, errorResponse{err.Error()}
			case errors.Is(err, store.ErrNotFound):
				status, v = http.StatusNotFound, errorResponse{err.Error()}
			default:
				a.Log.Error("request failed", "path", r.URL.Path, "error", err.Error())
				status, v = http.StatusInternalServerError, errorResponse{"internal error; see serve.log"}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if err := json.NewEncoder(w).Encode(v); err != nil {
				a.Log.Warn("response not written", "error", err.Error())
			}
		})
	}
	handle("/api/overview", a.overview)
	handle("/api/sessions", a.sessions)
	handle("/api/sessions/{id}", a.session)
	handle("/api/sessions/{id}/events", a.events)
	handle("/api/sessions/{id}/diff", a.diff)
	mux.HandleFunc("GET /api/sessions/{id}/export", a.export)
	handle("/api/usage", a.usage)
	handle("/api/findings", a.findings)
	handle("/api/search", a.search)
	handle("/api/workstation", a.workstation)
	handle("/api/settings", a.settings)
	mux.HandleFunc("POST /api/settings", a.saveSettings)
	handle("/api/agents", a.agents)
	handle("/api/providers", func(*http.Request) (any, error) { return providers(), nil })
	mux.HandleFunc("GET /api/events/stream", a.stream)
	handle("/api/", func(*http.Request) (any, error) { return nil, store.ErrNotFound })
}

// period reads ?days=N. 0 means everything.
func (a *API) period(r *http.Request) (int, time.Time, error) {
	days := defaultDays
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxDays {
			return 0, time.Time{}, badRequest(fmt.Sprintf("days must be 0 to %d", maxDays))
		}
		days = n
	}
	if days == 0 {
		return 0, time.Time{}, nil
	}
	// Whole days: from midnight, today included.
	now := a.now().In(a.zone())
	return days, time.Date(now.Year(), now.Month(), now.Day()-days+1, 0, 0, 0, 0, a.zone()), nil
}

func (a *API) filter() store.SessionFilter {
	return store.SessionFilter{IdleTimeout: a.IdleTimeout, Now: a.now()}
}

func (a *API) report(ctx context.Context, since time.Time, sessionID, agent string) (usage.Report, usage.Table, string, error) {
	// Read each time, so that edits to the override apply at once.
	table, tableErr := usage.LoadTable(a.Home)
	warning := ""
	if tableErr != nil {
		if table == nil {
			return usage.Report{}, nil, "", tableErr
		}
		warning = tableErr.Error()
	}
	rows, err := a.DB.ListAPIRequests(ctx, since, sessionID)
	if err != nil {
		return usage.Report{}, nil, "", err
	}
	if agent != "" {
		rows = slices.DeleteFunc(rows, func(r usage.Row) bool { return r.Provider() != agent })
	}
	return usage.Summarize(rows, table, a.zone()), table, warning, nil
}

func (a *API) overview(r *http.Request) (any, error) {
	days, since, err := a.period(r)
	if err != nil {
		return nil, err
	}
	agent, err := providerParam(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	out := overviewResponse{Days: days}
	if out.Activity, err = a.DB.Activity(ctx, since, agent); err != nil {
		return nil, err
	}
	report, _, _, err := a.report(ctx, since, "", agent)
	if err != nil {
		return nil, err
	}
	out.Usage, out.ByDay = report.Total, report.ByDay
	if out.Coverage, err = a.DB.Coverage(ctx, since, agent); err != nil {
		return nil, err
	}
	if out.TopTools, err = a.DB.TopTools(ctx, since, topTools, agent); err != nil {
		return nil, err
	}
	filter := a.filter()
	filter.Limit, filter.Provider, filter.HideEmpty = recentSessions, agent, true
	if out.Recent, err = a.DB.ListSessions(ctx, filter); err != nil {
		return nil, err
	}
	if out.Recent == nil {
		out.Recent = []store.Session{}
	}
	return out, nil
}

func (a *API) sessions(r *http.Request) (any, error) {
	q := r.URL.Query()
	filter := a.filter()
	agent, err := providerParam(r)
	if err != nil {
		return nil, err
	}
	filter.Search, filter.Project, filter.Status, filter.Provider = q.Get("q"), q.Get("project"), q.Get("status"), agent
	filter.HideEmpty = q.Get("all") != "1"
	limit := defaultSessions
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxSessions {
			return nil, badRequest(fmt.Sprintf("limit must be 1 to %d", maxSessions))
		}
		limit = n
	}
	filter.Limit = limit + 1 // to learn whether there are more
	sessions, err := a.DB.ListSessions(r.Context(), filter)
	if err != nil {
		return nil, err
	}
	out := sessionsResponse{Sessions: sessions, More: len(sessions) > limit}
	if out.More {
		out.Sessions = sessions[:limit]
	}
	if out.Sessions == nil {
		out.Sessions = []store.Session{}
	}
	return out, nil
}

func (a *API) session(r *http.Request) (any, error) {
	s, err := a.DB.GetSession(r.Context(), r.PathValue("id"), a.filter())
	if err != nil {
		return nil, err
	}
	report, _, _, err := a.report(r.Context(), time.Time{}, s.ID, "")
	if err != nil {
		return nil, err
	}
	return sessionResponse{Session: s, Usage: report}, nil
}

func (a *API) events(r *http.Request) (any, error) {
	s, err := a.DB.GetSession(r.Context(), r.PathValue("id"), a.filter())
	if err != nil {
		return nil, err
	}
	events, err := a.DB.ListEvents(r.Context(), store.EventFilter{SessionID: s.ID})
	if err != nil {
		return nil, err
	}
	findings, err := a.DB.ListFindings(r.Context(), store.FindingFilter{SessionID: s.ID})
	if err != nil {
		return nil, err
	}
	out := eventsResponse{Rows: event.Timeline(events), Findings: map[string][]store.Finding{}}
	for _, f := range findings {
		out.Findings[f.EventID] = append(out.Findings[f.EventID], f)
	}
	return out, nil
}

// export sends a session's events as JSON Lines, to be saved.
func (a *API) export(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(errorResponse{message})
	}
	s, err := a.DB.GetSession(r.Context(), r.PathValue("id"), a.filter())
	if errors.Is(err, store.ErrNotFound) {
		fail(http.StatusNotFound, err.Error())
		return
	}
	var lines [][]byte
	if err == nil {
		lines, err = a.DB.ExportSession(r.Context(), s.ID)
	}
	if err != nil {
		a.Log.Error("export failed", "error", err.Error())
		fail(http.StatusInternalServerError, "internal error; see serve.log")
		return
	}
	// The ID comes from a hook payload, so only safe characters name the file.
	name := strings.Map(func(c rune) rune {
		if c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			return c
		}
		return '_'
	}, s.ID)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.jsonl"`)
	for _, line := range lines {
		if _, err := fmt.Fprintf(w, "%s\n", line); err != nil {
			return
		}
	}
}

func (a *API) usage(r *http.Request) (any, error) {
	days, since, err := a.period(r)
	if err != nil {
		return nil, err
	}
	agent, err := providerParam(r)
	if err != nil {
		return nil, err
	}
	out := usageResponse{Days: days}
	if out.Report, out.Prices, out.PriceWarning, err = a.report(r.Context(), since, "", agent); err != nil {
		return nil, err
	}
	if out.Coverage, err = a.DB.Coverage(r.Context(), since, agent); err != nil {
		return nil, err
	}
	return out, nil
}

// maxFindings bounds one response.
const maxFindings = 500

// findings lists findings. Triage is done with the CLI: the server changes
// nothing.
func (a *API) findings(r *http.Request) (any, error) {
	q := r.URL.Query()
	filter := store.FindingFilter{Status: q.Get("status"), Severity: q.Get("severity"), Limit: maxFindings + 1}
	if !slices.Contains([]string{"", store.FindingOpen, store.FindingAcknowledged, store.FindingDismissed}, filter.Status) {
		return nil, badRequest("unknown status")
	}
	if filter.Severity != "" && !slices.Contains(security.Severities, security.Severity(filter.Severity)) {
		return nil, badRequest("unknown severity")
	}
	if id := q.Get("session"); id != "" {
		s, err := a.DB.GetSession(r.Context(), id, a.filter())
		if err != nil {
			return nil, err
		}
		filter.SessionID = s.ID
	}
	findings, err := a.DB.ListFindings(r.Context(), filter)
	if err != nil {
		return nil, err
	}
	out := findingsResponse{Findings: findings, More: len(findings) > maxFindings, Remediations: map[string]string{}}
	if out.More {
		out.Findings = findings[:maxFindings]
	}
	// Broken rules of the user's only cost their advice.
	engine, err := security.Load(a.Home)
	if err != nil {
		a.Log.Warn("security rules", "error", err.Error())
	}
	if engine != nil {
		for _, f := range out.Findings {
			out.Remediations[f.Rule] = engine.Remediation(f.Rule)
		}
	}
	return out, nil
}

// maxMatches bounds one page of search results.
const maxMatches = 200

func (a *API) search(r *http.Request) (any, error) {
	q := r.URL.Query()
	filter := store.SearchFilter{
		Text: q.Get("q"), Kind: event.Kind(q.Get("kind")), Tool: q.Get("tool"),
		Severity: q.Get("severity"), Project: q.Get("project"), Limit: maxMatches + 1,
	}
	agent, err := providerParam(r)
	if err != nil {
		return nil, err
	}
	filter.Provider = agent
	if filter.Kind != "" && !slices.Contains(event.Kinds, filter.Kind) {
		return nil, badRequest("unknown kind")
	}
	if filter.Severity != "" && !slices.Contains(security.Severities, security.Severity(filter.Severity)) {
		return nil, badRequest("unknown severity")
	}
	if q.Get("days") != "" {
		var err error
		if _, filter.Since, err = a.period(r); err != nil {
			return nil, err
		}
	}
	if id := q.Get("session"); id != "" {
		s, err := a.DB.GetSession(r.Context(), id, a.filter())
		if err != nil {
			return nil, err
		}
		filter.SessionID = s.ID
	}
	matches, err := a.DB.Search(r.Context(), filter)
	if err != nil {
		return nil, err
	}
	out := searchResponse{Matches: matches, More: len(matches) > maxMatches, Kinds: event.Kinds}
	if out.More {
		out.Matches = matches[:maxMatches]
	}
	out.Options, err = a.DB.SearchOptions(r.Context())
	return out, err
}

// stream sends each new event as a server-sent event. Hooks write from other
// processes, so it polls the database.
func (a *API) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	poll, heartbeat := a.Poll, a.Heartbeat
	if poll <= 0 {
		poll = time.Second
	}
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	ctx := r.Context()
	// A browser reconnecting says where it was; a new one starts from now.
	last, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if err != nil {
		if last, err = a.DB.LastSeq(ctx); err != nil {
			a.Log.Error("event stream", "error", err.Error())
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "retry: 2000\n\n")
	flusher.Flush()

	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	quiet := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		events, err := a.DB.EventsAfter(ctx, last, streamBatch)
		if err != nil {
			if ctx.Err() == nil {
				a.Log.Warn("event stream", "error", err.Error())
			}
			return // the browser reconnects
		}
		for _, e := range events {
			// An encoded envelope has no line breaks.
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, e.Event); err != nil {
				return
			}
			last = e.Seq
		}
		switch {
		case len(events) > 0:
		case time.Since(quiet) >= heartbeat:
			if _, err := fmt.Fprint(w, ": still here\n\n"); err != nil {
				return
			}
		default:
			continue
		}
		quiet = time.Now()
		flusher.Flush()
	}
}
