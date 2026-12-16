package manager

import (
	"maps"
	"os"
	"testing"
)

func TestQuestionNotesExcelRecoveryAndSQLiteHistory(t *testing.T) {
	legacy := sqliteFixture(t, "Quiz")
	const id = "0001"
	original := map[string]string{"Q1": "first line\nsecond line", "Q2": "=1+2"}
	if err := legacy.SaveGradeWithNotes(id, nil, nil, original, nil, AuditActor{}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.WriteExcelReport(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(legacy.CSVPath); err != nil {
		t.Fatal(err)
	}
	reopened, _ := NewDataManager(legacy.AssignmentDir)
	if reopened == nil || !reopened.StudentByID(id).IsSubmitted || !maps.Equal(reopened.StudentByID(id).QuestionNotes, original) {
		t.Fatal("Excel recovery lost a note")
	}
	if _, err := MigrateSQLite("apply", "Quiz"); err != nil {
		t.Fatal(err)
	}
	db, _ := NewDataManager(legacy.AssignmentDir)
	if db == nil || !maps.Equal(db.StudentByID(id).QuestionNotes, original) {
		t.Fatal("migration lost a note")
	}
	if err := db.SaveGradeWithNotes(id, nil, nil, map[string]string{"Q1": "updated"}, nil, AuditActor{}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplayGradeChange(id, "undo", AuditActor{}); err != nil {
		t.Fatal(err)
	}
	db, _ = NewDataManager(legacy.AssignmentDir)
	if db == nil || !maps.Equal(db.StudentByID(id).QuestionNotes, original) {
		t.Fatal("undo and reopen did not restore both notes")
	}
}
