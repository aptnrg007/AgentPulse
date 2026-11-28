package usage

import (
	"cmp"
	"slices"
	"time"
)

// Row is a stored request with the project of its session.
type Row struct {
	APIRequest
	ProjectID, Project string
}

// Totals adds up requests. Both costs are estimates, never billing.
type Totals struct {
	Requests         int   `json:"requests"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	// ReportedUSD sums Claude Code's own estimate.
	ReportedUSD float64 `json:"reported_estimate_usd"`
	// TableUSD prices the tokens from the pricing table.
	TableUSD float64 `json:"table_estimate_usd"`
	// Requests that a figure leaves out.
	Unreported int `json:"requests_without_reported_estimate"`
	Unpriced   int `json:"requests_without_table_price"`
}

func (t *Totals) add(r Row, table Table) {
	t.Requests++
	t.InputTokens += r.InputTokens
	t.OutputTokens += r.OutputTokens
	t.CacheReadTokens += r.CacheReadTokens
	t.CacheWriteTokens += r.CacheWriteTokens
	if r.ReportedCostUSD != nil {
		t.ReportedUSD += *r.ReportedCostUSD
	} else {
		t.Unreported++
	}
	if cost, ok := table.Estimate(r.APIRequest); ok {
		t.TableUSD += cost
	} else {
		t.Unpriced++
	}
}

// Group is the totals for one day, week, model, project or session.
type Group struct {
	// Key identifies the group: a date, a model or an ID.
	Key string `json:"key"`
	// Label is a name to show, when the key is not one.
	Label string `json:"label,omitempty"`
	Totals
}

// Report is usage over a period.
type Report struct {
	Total     Totals  `json:"total"`
	ByDay     []Group `json:"by_day"`
	ByWeek    []Group `json:"by_week"` // keyed by the Monday
	ByModel   []Group `json:"by_model"`
	ByProject []Group `json:"by_project"`
	BySession []Group `json:"by_session"`
}

type grouping map[string]*Group

func (g grouping) add(key, label string, r Row, table Table) {
	group, ok := g[key]
	if !ok {
		group = &Group{Key: key, Label: label}
		g[key] = group
	}
	group.add(r, table)
}

func (g grouping) sorted(order func(a, b Group) int) []Group {
	out := make([]Group, 0, len(g))
	for _, v := range g {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b Group) int { return cmp.Or(order(a, b), cmp.Compare(a.Key, b.Key)) })
	return out
}

// Summarize groups requests. Days and weeks are those of zone.
func Summarize(rows []Row, table Table, zone *time.Location) Report {
	var total Totals
	days, weeks, models, projects, sessions := grouping{}, grouping{}, grouping{}, grouping{}, grouping{}
	for _, r := range rows {
		total.add(r, table)
		local := r.Time.In(zone)
		days.add(local.Format(time.DateOnly), "", r, table)
		sinceMonday := (int(local.Weekday()) + 6) % 7
		weeks.add(local.AddDate(0, 0, -sinceMonday).Format(time.DateOnly), "", r, table)
		models.add(r.Model, "", r, table)
		projects.add(r.ProjectID, r.Project, r, table)
		sessions.add(r.SessionID, r.Project, r, table)
	}
	byKey := func(a, b Group) int { return cmp.Compare(a.Key, b.Key) }
	biggest := func(a, b Group) int { return cmp.Compare(b.ReportedUSD, a.ReportedUSD) }
	return Report{
		Total: total, ByDay: days.sorted(byKey), ByWeek: weeks.sorted(byKey),
		ByModel: models.sorted(biggest), ByProject: projects.sorted(biggest), BySession: sessions.sorted(biggest),
	}
}

// Coverage says how much of the activity has usage data. Sessions without it
// make every total an undercount: `serve` was not running, or telemetry was off.
type Coverage struct {
	SessionsWithUsage    int `json:"sessions_with_usage"`
	SessionsWithoutUsage int `json:"sessions_without_usage"`
}
