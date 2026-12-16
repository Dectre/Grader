package manager

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func sqliteFixture(t *testing.T, name string) *DataManager {
	t.Helper()
	workspace := filepath.Join(t.TempDir(), "grading # samples")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	assignment := filepath.Join(assignmentsDir, name)
	dm := newManager(assignment)
	for _, dir := range []string{dm.DataDir, dm.OutputDir, dm.PDFDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, registryPath(), `{"assignments":[{"name":"Quiz"}]}`)
	writeFixture(t, filepath.Join(dm.DataDir, "students.csv"), "First Name,Last Name,Username\nTest,One,0002\nTest,Two,0001\nTest,Three,0003\n")
	writeFixture(t, filepath.Join(dm.DataDir, "rubric.csv"), "Question,Max Grade\nQ1,5\nQ2,10\n")
	loaded, setup := NewDataManager(assignment)
	if loaded == nil || setup {
		t.Fatal("could not load synthetic assignment")
	}
	return loaded
}

func writeFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSQLitePreviewApplySaveRollback(t *testing.T) {
	old := sqliteFixture(t, "Quiz")
	memo := "draft line one\nline two"
	absent := true
	for _, update := range []struct {
		id     string
		grades map[string]any
		absent *bool
	}{
		{"0002", map[string]any{"Q1": 0.0, "Q2": 7.125}, nil},
		{"0001", map[string]any{"Q2": 5.5}, nil},
		{"0003", map[string]any{}, &absent},
	} {
		if err := old.SaveGrade(update.id, update.grades, &memo, update.absent); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.SetFlag("0001", true); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(old.PDFDir, "unassigned.pdf")
	writeFixture(t, pdf, "%PDF-1.4\nsynthetic\n%%EOF")
	_, version, _, err := old.PreviewDocument("0002", "unassigned.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if err = old.ChangeDocument("0002", DocumentChoice{Name: "unassigned.pdf", Version: version}); err != nil {
		t.Fatal(err)
	}
	if err = old.ChangeDocument("0003", DocumentChoice{}); err != nil {
		t.Fatal(err)
	}
	rawCSV, rawRegistry := readFixture(t, old.CSVPath), readFixture(t, registryPath())
	preview, err := MigrateSQLite("preview", "Quiz")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Result != "preview only" || preview.Before != preview.After || len(preview.Differences) != 0 ||
		preview.Before != (SnapshotCounts{Students: 3, Questions: 2, Marks: 3, Submitted: 3, Absent: 1, Flagged: 1, LinkedPDFs: 1, Total: 12.625}) {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if _, err = os.Stat(old.sqliteDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview published storage", err)
	}
	entries, err := os.ReadDir(old.OutputDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatal("preview left files in assignment", entry.Name())
		}
	}
	if !bytes.Equal(rawCSV, readFixture(t, old.CSVPath)) || !bytes.Equal(rawRegistry, readFixture(t, registryPath())) {
		t.Fatal("preview modified legacy input")
	}
	applied, err := MigrateSQLite("apply", "Quiz")
	if err != nil {
		t.Fatal(err)
	}
	if applied.Result != "migrated" || !bytes.Equal(rawCSV, readFixture(t, filepath.Join(applied.Backup, "grades.csv"))) ||
		!bytes.Equal(rawRegistry, readFixture(t, filepath.Join(applied.Backup, "assignments.json"))) {
		t.Fatal("missing verified backup", applied)
	}
	if second, err := MigrateSQLite("apply", "Quiz"); err != nil || second.Result != "already migrated" || second.Before != applied.After || second.Backup != "" {
		t.Fatal("migration is not idempotent", second, err)
	}
	first, setup := NewDataManager(old.AssignmentDir)
	second, _ := NewDataManager(old.AssignmentDir)
	if first == nil || second == nil || setup {
		t.Fatal("SQLite reopen failed")
	}
	if diffs := compareSnapshots(old, first); len(diffs) > 0 {
		t.Fatal(diffs)
	}
	if err = first.SaveGrade("0002", map[string]any{"Q2": 9.75}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err = second.SetFlag("0002", true); !errors.Is(err, ErrRecordConflict) {
		t.Fatal("stale writer succeeded", err)
	}
	if second.StudentByID("0002").Flagged {
		t.Fatal("stale write mutated memory")
	}
	if !bytes.Equal(rawCSV, readFixture(t, old.CSVPath)) {
		t.Fatal("SQLite save rewrote the legacy CSV")
	}
	if _, err = ImportCSV(old.AssignmentDir, "students", []byte("ignored"), true); err == nil {
		t.Fatal("SQLite roster import was allowed")
	}
	if err = first.ChangeDocument("0002", DocumentChoice{}); err != nil {
		t.Fatal(err)
	}
	reopened, _ := NewDataManager(old.AssignmentDir)
	if reopened == nil || reopened.StudentByID("0002").HasPDF || reopened.StudentByID("0002").TotalScore != 9.75 {
		t.Fatal("SQLite edits did not persist")
	}
	if _, err = os.Stat(pdf); err != nil {
		t.Fatal("source PDF was changed", err)
	}
	rollback, err := MigrateSQLite("rollback", "Quiz")
	if err != nil || rollback.Result != "rolled back" || len(rollback.Differences) > 0 {
		t.Fatal(rollback, err)
	}
	if _, err = os.Stat(rollback.Database); err != nil {
		t.Fatal("SQLite archive missing", err)
	}
	legacy, _ := NewDataManager(old.AssignmentDir)
	if legacy == nil || legacy.sqliteVersions != nil || len(compareSnapshots(reopened, legacy)) > 0 {
		t.Fatal("rollback lost data")
	}
}

func TestSQLiteImportsWorkbookAndRequiresActiveDatabase(t *testing.T) {
	old := sqliteFixture(t, "Quiz")
	if err := old.SaveGrade("0002", map[string]any{"Q1": 4.0, "Q2": 8.0}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := old.WriteExcelReport(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(old.CSVPath); err != nil {
		t.Fatal(err)
	}
	applied, err := MigrateSQLite("apply", "Quiz")
	if err != nil || applied.Source != "Excel" || applied.After.Total != 12 {
		t.Fatal(applied, err)
	}
	db, err := openSQLite(applied.Database, "rw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO mark (student_id, question, score) VALUES ('missing','Q1',2)"); err == nil {
		t.Error("foreign key not enforced")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(applied.Database, applied.Database+".saved"); err != nil {
		t.Fatal(err)
	}
	if fallback, _ := NewDataManager(old.AssignmentDir); fallback != nil {
		t.Fatal("missing SQLite database silently fell back to Excel")
	}
}
