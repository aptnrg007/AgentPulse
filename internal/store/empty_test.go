package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// A session with only a start and an end is empty. One with anything else, or
// with usage, is not.
func TestHideEmptySessions(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	ingest(t, s,
		ev("opened", event.SessionStarted, 0),
		ev("opened", event.SessionEnded, 1),
		ev("closed", event.SessionEnded, 2),
		ev("worked", event.SessionStarted, 3),
		ev("worked", event.TurnCompleted, 4),
		ev("billed", event.SessionStarted, 5),
	)
	if err := s.IngestAPIRequests(ctx, []usage.APIRequest{
		{RequestID: "r", SessionID: "claude_code:billed", Time: base.Add(6 * time.Second), Model: "m"},
	}); err != nil {
		t.Fatal(err)
	}
	list := func(f SessionFilter) []string {
		got, err := s.ListSessions(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, v := range got {
			ids = append(ids, v.ID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := list(SessionFilter{HideEmpty: true}); !slices.Equal(got, []string{"claude_code:billed", "claude_code:worked"}) {
		t.Errorf("hidden: %v", got)
	}
	if got := list(SessionFilter{}); len(got) != 4 {
		t.Errorf("all: %v", got)
	}
	// The limit counts the sessions shown, not those left out.
	if got := list(SessionFilter{HideEmpty: true, Limit: 2}); len(got) != 2 {
		t.Errorf("limited: %v", got)
	}
	activity, err := s.Activity(ctx, time.Time{}, "")
	if err != nil || activity.Sessions != 2 {
		t.Errorf("active sessions = %+v %v, want the two that are not empty", activity, err)
	}
}
