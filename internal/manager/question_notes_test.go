package manager

import (
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/xuri/excelize/v2"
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

func TestExcelQuestionSheetsIncludeFullRoster(t *testing.T) {
	dm := sqliteFixture(t, "Quiz")
	memo := "General note"
	const questionNote = "=1+2"
	if err := dm.SaveGradeWithNotes("0002", map[string]any{"Q1": 0.0, "Q2": 7.125}, &memo,
		map[string]string{"Q1": questionNote}, nil, AuditActor{}); err != nil {
		t.Fatal(err)
	}
	if err := dm.WriteExcelReport(); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenFile(dm.ExcelPath)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if got := book.GetSheetList(); !slices.Equal(got, []string{"Sheet1", "Q1", "Q2"}) {
		t.Fatal(got)
	}
	options := excelize.Options{RawCellValue: true}
	for _, sheet := range []string{"Q1", "Q2"} {
		rows, err := book.GetRows(sheet, options)
		if err != nil || len(rows) != 5 {
			t.Fatal(sheet, rows, err)
		}
		if !slices.Equal(rows[0], []string{"Question", sheet}) ||
			!slices.Equal(rows[1], []string{"First Name", "Last Name", "Student ID", "Grade", "Question Note"}) {
			t.Fatal(sheet, rows[:2])
		}
		if !slices.Equal(rows[3], []string{"Test", "Two", "0001"}) ||
			!slices.Equal(rows[4], []string{"Test", "Three", "0003"}) {
			t.Fatal("ungraded students missing or reordered", sheet, rows[3:])
		}
		first := []string{"Test", "One", "0002", "0", questionNote}
		if sheet == "Q2" {
			first = []string{"Test", "One", "0002", "7.125"}
		}
		if !slices.Equal(rows[2], first) {
			t.Fatal(sheet, rows[2])
		}
	}
	desc, err := book.GetCellValue("Sheet1", "G8")
	if err != nil || desc != memo {
		t.Fatal(desc, err)
	}
	formula, err := book.GetCellFormula("Q1", "E3")
	if err != nil || formula != "" {
		t.Fatal("note was interpreted as a formula", formula, err)
	}
}

func TestRecoverLegacyQuestionNotesSheet(t *testing.T) {
	dm := sqliteFixture(t, "Quiz")
	if err := dm.WriteExcelReport(); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenFile(dm.ExcelPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, sheet := range []string{"Q1", "Q2"} {
		if err := book.DeleteSheet(sheet); err != nil {
			t.Fatal(err)
		}
	}
	const legacy = "Question Notes"
	if _, err := book.NewSheet(legacy); err != nil {
		t.Fatal(err)
	}
	header := []string{"Student ID", "Question", "Note"}
	note := []string{"0001", "Q2", "Keep this note"}
	if err := book.SetSheetRow(legacy, "A1", &header); err != nil {
		t.Fatal(err)
	}
	if err := book.SetSheetRow(legacy, "A2", &note); err != nil {
		t.Fatal(err)
	}
	if err := book.Save(); err != nil {
		t.Fatal(err)
	}
	if err := book.Close(); err != nil {
		t.Fatal(err)
	}
	restored, _ := NewDataManager(dm.AssignmentDir)
	if restored == nil || restored.StudentByID("0001").QuestionNotes["Q2"] != note[2] {
		t.Fatal("could not restore the old worksheet")
	}
}
