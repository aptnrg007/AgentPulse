package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

func found(id, severity string) event.Finding {
	return event.Finding{Fingerprint: id, Rule: "r." + id, Category: "secret", Severity: severity,
		Source: "secret", Evidence: "e"}
}

func TestFindings(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	with := func(findings ...event.Finding) func(*event.Envelope) {
		return func(e *event.Envelope) { e.Findings = findings }
	}
	first := ev("a", event.ToolStarted, 0, with(found("aa1", "medium"), found("aa2", "info")))
	later := ev("a", event.ToolCompleted, 1, with(found("aa1", "medium"), found("bb", "critical")))
	ingest(t, s, first, later)

	list := func(f FindingFilter) string {
		t.Helper()
		got, err := s.ListFindings(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range got {
			out = append(out, v.ID+"/"+v.Status)
		}
		return strings.Join(out, " ")
	}
	if got := list(FindingFilter{}); got != "bb/open aa1/open aa2/open" {
		t.Fatalf("got %q", got)
	}

	for prefix, want := range map[string]error{"aa": ErrAmbiguousFinding, "zz": ErrNoFinding, "": ErrNoFinding} {
		if _, err := s.SetFindingStatus(ctx, prefix, FindingDismissed); !errors.Is(err, want) {
			t.Errorf("%q: %v", prefix, err)
		}
	}
	if _, err := s.SetFindingStatus(ctx, "bb", "gone"); err == nil {
		t.Error("accepted an unknown status")
	}
	changed, err := s.SetFindingStatus(ctx, "b", FindingDismissed)
	if err != nil || changed.ID != "bb" || changed.Status != FindingDismissed {
		t.Fatalf("%+v %v", changed, err)
	}
	// Seeing it again does not reopen it.
	ingest(t, s, later)
	added, err := s.AddFindings(ctx, later, []event.Finding{found("bb", "critical"), found("cc", "low")})
	if err != nil || added != 1 {
		t.Fatalf("added %d, %v", added, err)
	}
	if got := list(FindingFilter{}); got != "bb/dismissed aa1/open cc/open aa2/open" {
		t.Errorf("got %q", got)
	}
	for _, tt := range []struct {
		filter FindingFilter
		want   string
	}{
		{FindingFilter{Status: FindingOpen, Severity: "medium"}, "aa1/open"},
		{FindingFilter{SessionID: "claude_code:other"}, ""},
		{FindingFilter{Since: base.Add(1e9)}, "bb/dismissed cc/open"},
		{FindingFilter{Limit: 1}, "bb/dismissed"},
	} {
		if got := list(tt.filter); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.filter, got, tt.want)
		}
	}
}
