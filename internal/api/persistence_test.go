package api

import (
	"embed"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grader/internal/manager"
)

func fixture(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	for _, file := range []string{"students.csv", "rubric.csv"} {
		data, err := os.ReadFile(filepath.Join("../../testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "Assignments/HW9/Data", file)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(dest, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	s := NewServer(embed.FS{})
	dm, setup := manager.NewDataManager("Assignments/HW9")
	if setup {
		t.Fatal("unexpected setup")
	}
	s.dm = dm
	return s
}

func post(s *Server, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, r)
	return w
}

const gradePath = "/api/student/0003/submit"
const initialGrade = `{"grades":{"Q1":0,"Q2":15},"comments":"first"}`

func TestFailedWritePreservesGradeAndFlag(t *testing.T) {
	s := fixture(t)
	if w := post(s, gradePath, initialGrade); w.Code != 200 {
		t.Fatal(w.Body)
	}
	original := s.dm.CSVPath
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	s.dm.CSVPath = s.dm.OutputDir // cannot replace a directory
	for path, body := range map[string]string{gradePath: `{"grades":{"Q1":7},"comments":"second"}`, "/api/student/0003/flag": `{"flagged":true}`} {
		if w := post(s, path, body); w.Code < 400 {
			t.Errorf("%s returned %d", path, w.Code)
		}
	}
	st := s.dm.Students[0]
	if st.Flagged || st.Description != "first" || st.Grades["Q1"] != 0.0 {
		t.Error("uncommitted student visible")
	}
	after, err := os.ReadFile(original)
	if err != nil || string(before) != string(after) {
		t.Error("snapshot changed")
	}
}

func TestExcelFailureIsSeparate(t *testing.T) {
	s := fixture(t)
	s.dm.ExcelPath = s.dm.OutputDir
	w := post(s, gradePath, initialGrade)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "report_error") {
		t.Fatal(w.Code, w.Body)
	}
	dm, setup := manager.NewDataManager(s.dm.AssignmentDir)
	if setup || dm.Students[0].TotalScore != 15 {
		t.Error("CSV commit missing")
	}
}

func TestCorruptSnapshotDoesNotGetRewritten(t *testing.T) {
	s := fixture(t)
	const broken = "a,b,c\n\"unfinished"
	if err := os.WriteFile(s.dm.CSVPath, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	dm, _ := manager.NewDataManager(s.dm.AssignmentDir)
	got, err := os.ReadFile(s.dm.CSVPath)
	if dm != nil || err != nil || string(got) != broken {
		t.Fatal("opened or overwrote unreadable state")
	}
}
