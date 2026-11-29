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
	// ReportedUSD sums the agents' own estimates. Not every agent gives one.
	ReportedUSD float64 `json:"reported_estimate_usd"`
	// TableUSD prices the tokens from the pricing table.
	TableUSD float64 `json:"table_estimate_usd"`
	// EstimateUSD takes each request's reported estimate, or else its table
	// price, so that agents can be added up.
	EstimateUSD float64 `json:"estimate_usd"`
	// Requests that a figure leaves out.
	Unreported int `json:"requests_without_reported_estimate"`
	Unpriced   int `json:"requests_without_table_price"`
	// Unestimated have neither, and are missing from EstimateUSD.
	Unestimated int `json:"requests_without_estimate"`
}

func (t *Totals) add(r Row, table Table) {
	t.Requests++
	t.InputTokens += r.InputTokens
	t.OutputTokens += r.OutputTokens
	t.CacheReadTokens += r.CacheReadTokens
	t.CacheWriteTokens += r.CacheWriteTokens
	cost, priced := table.Estimate(r.APIRequest)
	if priced {
		t.TableUSD += cost
	} else {
		t.Unpriced++
	}
	switch {
	case r.ReportedCostUSD != nil:
		t.ReportedUSD += *r.ReportedCostUSD
		t.EstimateUSD += *r.ReportedCostUSD
	case priced:
		t.Unreported++
		t.EstimateUSD += cost
	default:
		t.Unreported++
		t.Unestimated++
	}
}

// Group is the totals for one day, week, model, project or session.
type Group struct {
	// Key identifies the group: a date, a model or an ID.
	Key string `json:"key"`
	// Label is a name to show, when the key is not one.
	Label string `json:"label,omitempty"`
	// Provider is the agent, when all the group's requests are from one.
	Provider string `json:"provider,omitempty"`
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
	// ByProvider is keyed by agent.
	ByProvider []Group `json:"by_provider"`
}

type grouping map[string]*Group

func (g grouping) add(key, label string, r Row, table Table) {
	group, ok := g[key]
	if !ok {
		group = &Group{Key: key, Label: label, Provider: r.Provider()}
		g[key] = group
	} else if group.Provider != r.Provider() {
		group.Provider = ""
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
	providers := grouping{}
	for _, r := range rows {
		total.add(r, table)
		local := r.Time.In(zone)
		days.add(local.Format(time.DateOnly), "", r, table)
		sinceMonday := (int(local.Weekday()) + 6) % 7
		weeks.add(local.AddDate(0, 0, -sinceMonday).Format(time.DateOnly), "", r, table)
		models.add(r.Model, "", r, table)
		projects.add(r.ProjectID, r.Project, r, table)
		sessions.add(r.SessionID, r.Project, r, table)
		providers.add(r.Provider(), "", r, table)
	}
	byKey := func(a, b Group) int { return cmp.Compare(a.Key, b.Key) }
	biggest := func(a, b Group) int { return cmp.Compare(b.EstimateUSD, a.EstimateUSD) }
	return Report{
		Total: total, ByDay: days.sorted(byKey), ByWeek: weeks.sorted(byKey),
		ByModel: models.sorted(biggest), ByProject: projects.sorted(biggest), BySession: sessions.sorted(biggest),
		ByProvider: providers.sorted(biggest),
	}
}

// Coverage says how much of the activity has usage data. Sessions without it
// make every total an undercount: `serve` was not running, or telemetry was off.
type Coverage struct {
	SessionsWithUsage    int `json:"sessions_with_usage"`
	SessionsWithoutUsage int `json:"sessions_without_usage"`
}
