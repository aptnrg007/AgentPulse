package store

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestInventory(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	if w, err := s.Workstation(ctx); err != nil || w != nil {
		t.Fatalf("empty: %+v %v", w, err)
	}

	first, later := time.UnixMilli(1000).UTC(), time.UnixMilli(2000).UTC()
	for _, w := range []Workstation{{"old", "linux", "amd64", first}, {"new", "linux", "arm64", later}} {
		if err := s.SaveWorkstation(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if w, err := s.Workstation(ctx); err != nil || *w != (Workstation{"new", "linux", "arm64", later}) {
		t.Errorf("workstation: %+v %v", w, err)
	}

	i := Installation{Provider: "claude_code", SettingsFile: "/f", Binary: "/b", Events: []string{"Stop"},
		AgentVersion: "1.0.0", UpdatedAt: first}
	if err := s.SaveInstallation(ctx, i); err != nil {
		t.Fatal(err)
	}
	// A reinstall that cannot read the version keeps the last one.
	i.Events, i.AgentVersion, i.UpdatedAt = []string{"SessionStart", "Stop"}, "", later
	if err := s.SaveInstallation(ctx, i); err != nil {
		t.Fatal(err)
	}
	got, err := s.Installations(ctx)
	want := i
	want.AgentVersion, want.InstalledAt = "1.0.0", first
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("installations: %+v %v", got, err)
	}

	// Clearing what was recorded does not forget what is installed.
	if _, err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Installations(ctx); err != nil || len(got) != 1 {
		t.Errorf("after clear: %+v %v", got, err)
	}
	if err := s.DeleteInstallation(ctx, "claude_code", "/f"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Installations(ctx); err != nil || len(got) != 0 {
		t.Errorf("after delete: %+v %v", got, err)
	}
}
