package sheets

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestSavedGradesRebuildPendingSyncAfterRestart(t *testing.T) {
	var linked Destination
	var sent []float64
	score := 2.0
	offline := true
	publisher := publishFunc(func(_ context.Context, d Destination, rows [][]any) error {
		if linked.Tab != 0 && linked != d {
			t.Fatal("replaced existing destination on retry")
		}
		linked = d
		if offline {
			return errors.New("offline")
		}
		sent = append(sent, rows[1][1].(float64))
		return nil
	})
	path := filepath.Join(t.TempDir(), "sync.json")
	snapshot := func(_ string) ([][]any, error) {
		return [][]any{{"ID", "Score"}, {"0002", score}}, nil
	}
	runner := Open(path, publisher, "robot@example.test", "")
	if err := runner.Connect("assignment", "spreadsheet"); err != nil {
		t.Fatal(err)
	}
	runner.process(t.Context(), "assignment", snapshot)
	if state := runner.Status("assignment").State; state != "retry" {
		t.Fatal(state)
	}
	// Local saves proceed while offline. The restart discovers their newest state.
	score = 6.0
	offline = false
	runner = Open(path, publisher, "robot@example.test", "")
	runner.process(t.Context(), "assignment", snapshot)
	if state := runner.Status("assignment"); state.State != "synced" || state.LastSync == "" || len(sent) != 1 || sent[0] != 6 {
		t.Fatal(state, sent)
	}
	runner = Open(path, publisher, "", "")
	runner.process(t.Context(), "assignment", snapshot)
	if len(sent) != 1 {
		t.Fatal("unchanged snapshot was uploaded again")
	}
	score = 7.0
	runner.Request("assignment", false)
	runner.process(t.Context(), "assignment", snapshot)
	if len(sent) != 2 || sent[1] != 7 {
		t.Fatal(sent)
	}
	if err := runner.Pause("assignment"); err != nil {
		t.Fatal(err)
	}
	score = 8.0
	runner = Open(path, publisher, "", "")
	runner.Request("assignment", false)
	runner.process(t.Context(), "assignment", snapshot)
	if len(sent) != 2 || runner.Status("assignment").Enabled {
		t.Fatal("paused connection published a grade")
	}
	if err := runner.Connect("assignment", "spreadsheet"); err != nil {
		t.Fatal(err)
	}
	runner.process(t.Context(), "assignment", snapshot)
	if len(sent) != 3 || sent[2] != 8 {
		t.Fatal(sent)
	}
}
