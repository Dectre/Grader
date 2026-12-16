package manager

import (
	"errors"
	"testing"
)

func TestGradeHistoryUndoRedoAndDocumentBoundary(t *testing.T) {
	old := sqliteFixture(t, "Quiz")
	if _, err := MigrateSQLite("apply", "Quiz"); err != nil {
		t.Fatal(err)
	}
	dm, _ := NewDataManager(old.AssignmentDir)
	const id = "0002"
	actor := AuditActor{Name: "Synthetic marker", Reason: "Review adjustment"}
	memo := "grade note"
	if err := dm.SaveGradeAs(id, map[string]any{"Q1": 0.0, "Q2": 7.125}, &memo, nil, actor); err != nil {
		t.Fatal(err)
	}
	if err := dm.SetFlagAs(id, true, actor); err != nil {
		t.Fatal(err)
	}
	stale, _ := NewDataManager(old.AssignmentDir)
	if err := dm.ReplayGradeChange(id, "undo", actor); err != nil {
		t.Fatal(err)
	}
	if stale.StudentByID(id).Flagged != true {
		t.Fatal("fixture for stale view changed")
	}
	if err := stale.SetFlag(id, false); !errors.Is(err, ErrRecordConflict) {
		t.Fatal(err)
	}
	if err := dm.ReplayGradeChange(id, "undo", actor); err != nil {
		t.Fatal(err)
	}
	state := dm.StudentByID(id)
	if state.IsSubmitted || state.Flagged || state.Grades["Q1"] != "" || state.Description != "" {
		t.Fatal("undo did not restore pending state", state)
	}
	dm, _ = NewDataManager(old.AssignmentDir)
	log, err := dm.GradeHistory(id)
	if err != nil || len(log.Events) != 4 || !log.Redo || log.Undo {
		t.Fatal(log, err)
	}
	if log.Events[0].Actor != actor.Name || log.Events[0].Reason != actor.Reason ||
		log.Events[3].Source != log.Events[0].ID || log.Events[3].Before.Grades["Q1"] != 0.0 {
		t.Fatal("audit event lost identity, reason or zero", log)
	}
	if err = dm.ReplayGradeChange(id, "redo", actor); err != nil {
		t.Fatal(err)
	}
	if err = dm.ReplayGradeChange(id, "redo", actor); err != nil {
		t.Fatal(err)
	}
	restored := dm.StudentByID(id)
	if !restored.Flagged || restored.TotalScore != 7.125 || restored.Description != memo {
		t.Fatal(restored)
	}
	if err = dm.ChangeDocument(id, DocumentChoice{}); err != nil {
		t.Fatal(err)
	}
	if err = dm.ReplayGradeChange(id, "undo", actor); !errors.Is(err, ErrHistoryEmpty) {
		t.Fatal("undo crossed the document revision", err)
	}
}

func TestHistoryWritesUpgradeSQLiteV1(t *testing.T) {
	old := sqliteFixture(t, "Quiz")
	if _, err := MigrateSQLite("apply", "Quiz"); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(old.sqlitePath(), "rw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE question_note; DROP TABLE grade_event; PRAGMA user_version=1;"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	dm, _ := NewDataManager(old.AssignmentDir)
	if dm == nil {
		t.Fatal("schema v1 could not open")
	}
	empty, err := dm.GradeHistory("0001")
	if err != nil || len(empty.Events) != 0 {
		t.Fatal(empty, err)
	}
	if err = dm.SaveGrade("0001", map[string]any{"Q1": 4.0}, nil, nil); err != nil {
		t.Fatal(err)
	}
	history, err := dm.GradeHistory("0001")
	if err != nil || len(history.Events) != 1 || history.Events[0].After.Grades["Q1"] != 4.0 {
		t.Fatal(history, err)
	}
}
