package usage

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

func table(t *testing.T) Table {
	t.Helper()
	tab, err := LoadTable(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return tab
}

// The expected costs are what Claude Code 2.1.332 reported for these requests.
func TestEstimateAgreesWithRecordedRequests(t *testing.T) {
	for name, tt := range map[string]struct {
		r    APIRequest
		want float64
	}{
		"sonnet main, 1h writes": {APIRequest{Model: "claude-sonnet-5-5", InputTokens: 2, OutputTokens: 570,
			CacheReadTokens: 21832, CacheWriteTokens: 14556, CacheWrite1hTokens: 14556}, 0.0661112},
		"sonnet subagent, 5m writes": {APIRequest{Model: "claude-sonnet-5-5", InputTokens: 2, OutputTokens: 121,
			CacheWriteTokens: 14182, CacheWrite5mTokens: 14182}, 0.036669},
		"haiku": {APIRequest{Model: "claude-haiku-5-5", InputTokens: 1272, OutputTokens: 19}, 0.0001367},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := table(t).Estimate(tt.r)
			if !ok || math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("got %.10f %v, want %.10f", got, ok, tt.want)
			}
		})
	}
	// The five requests of the M2 check, with their reported costs.
	var sum float64
	for _, r := range [][5]int64{{2, 157, 9444, 13115}, {2, 238, 22559, 192}, {2, 363, 22751, 286},
		{2, 159, 23037, 434}, {2, 91, 23471, 236}} {
		got, ok := table(t).Estimate(APIRequest{Model: "claude-haiku-5-5", InputTokens: r[0], OutputTokens: r[1],
			CacheReadTokens: r[2], CacheWriteTokens: r[3], CacheWrite1hTokens: r[3]})
		if !ok {
			t.Fatal("unpriced")
		}
		sum += got
	}
	if math.Abs(sum-0.00437022) > 1e-9 {
		t.Errorf("run = %.10f, want 0.00437022", sum)
	}
}

func TestEstimateTiersAndGaps(t *testing.T) {
	tab := table(t)
	cost := func(r APIRequest) float64 {
		got, ok := tab.Estimate(r)
		if !ok {
			t.Fatalf("unpriced: %+v", r)
		}
		return got
	}
	haiku := APIRequest{Model: "claude-haiku-5-5", InputTokens: 100_000}
	if got := cost(haiku); math.Abs(got-0.01) > 1e-12 {
		t.Errorf("at the threshold = %v", got)
	}
	haiku.CacheReadTokens = 1 // over it, counting cached input
	if got := cost(haiku); math.Abs(got-(0.05+0.05e-6)) > 1e-12 {
		t.Errorf("over the threshold = %v", got)
	}
	if got := cost(APIRequest{Model: "claude-sonnet-5-5", CacheWriteTokens: 1_000_000}); got != 2.5 {
		t.Errorf("writes with no lifetime = %v", got)
	}
	for _, model := range []string{"claude-sonnet-5-5[1m]", "claude-sonnet-5-5-20260930"} {
		if _, ok := tab.Estimate(APIRequest{Model: model}); !ok {
			t.Errorf("%s unpriced", model)
		}
	}
	for _, r := range []APIRequest{{Model: "claude-unknown-9"}, {Model: ""}, {Model: "claude-opus-5-5", Speed: "fast"}} {
		if _, ok := tab.Estimate(r); ok {
			t.Errorf("priced %+v", r)
		}
	}
}

func TestOverride(t *testing.T) {
	home := t.TempDir()
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(home, OverrideFile), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"claude-new":{"input":1,"output":2},"claude-sonnet-5-5":{"input":100,"output":200}}`)
	tab, err := LoadTable(home)
	if err != nil || tab["claude-new"].Output != 2 || tab["claude-sonnet-5-5"].Input != 100 || tab["claude-haiku-5-5"].Input != 0.10 {
		t.Errorf("%v %+v", err, tab)
	}
	for _, broken := range []string{"{", `{"m":{"inptu":1,"output":2}}`, `{"m":{"input":1}}`} {
		write(broken)
		tab, err := LoadTable(home)
		if err == nil || tab["claude-sonnet-5-5"].Input != 2 {
			t.Errorf("%s: %v, input %v", broken, err, tab["claude-sonnet-5-5"].Input)
		}
	}
}

func TestBuiltInPricesSayWhereTheyCameFrom(t *testing.T) {
	for model, p := range table(t) {
		if !strings.HasPrefix(p.SourceURL, "https://") {
			t.Errorf("%s: source %q", model, p.SourceURL)
		}
		if _, err := time.Parse(time.DateOnly, p.EffectiveDate); err != nil {
			t.Errorf("%s: date %q", model, p.EffectiveDate)
		}
	}
}

func TestSummarize(t *testing.T) {
	cost := 0.5
	zone := time.FixedZone("east", 2*3600)
	row := func(at, model, project, session string, reported *float64) Row {
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		return Row{APIRequest: APIRequest{Time: when, Model: model, SessionID: session, InputTokens: 1_000_000,
			ReportedCostUSD: reported}, ProjectID: "id-" + project, Project: project}
	}
	report := Summarize([]Row{
		row("2026-11-22T23:00:00Z", "claude-sonnet-5-5", "a", "s1", &cost), // Monday the 23rd, in zone
		row("2026-11-28T10:00:00Z", "claude-sonnet-5-5", "a", "s1", &cost),
		row("2026-11-28T11:00:00Z", "claude-mystery", "b", "s2", nil),
	}, table(t), zone)

	total := report.Total
	if total.Requests != 3 || total.InputTokens != 3_000_000 || total.ReportedUSD != 1 || total.TableUSD != 4 ||
		total.Unpriced != 1 || total.Unreported != 1 {
		t.Errorf("total = %+v", total)
	}
	keys := func(groups []Group) string {
		var out []string
		for _, g := range groups {
			out = append(out, g.Key)
		}
		return strings.Join(out, " ")
	}
	for name, tt := range map[string][2]string{
		"days":     {keys(report.ByDay), "2026-11-23 2026-11-28"},
		"weeks":    {keys(report.ByWeek), "2026-11-23"},
		"models":   {keys(report.ByModel), "claude-sonnet-5-5 claude-mystery"},
		"projects": {keys(report.ByProject), "id-a id-b"},
		"sessions": {keys(report.BySession), "s1 s2"},
	} {
		if tt[0] != tt[1] {
			t.Errorf("%s = %q, want %q", name, tt[0], tt[1])
		}
	}
	empty := Summarize(nil, table(t), zone)
	if empty.ByDay == nil || len(empty.ByDay) != 0 {
		t.Error("empty groups must encode as [], not null")
	}
}
