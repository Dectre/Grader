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
	if err := os.WriteFile("Assignments/assignments.json", []byte(`{"assignments":[{"id":"HW9","name":"HW9","folder":"HW9"},{"id":"HW10","name":"HW10","folder":"HW10"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(embed.FS{})
	dm, setup := manager.NewDataManager(filepath.Join("Assignments", "HW9"))
	if setup {
		t.Fatal("unexpected setup")
	}
	s.sessions["HW9"] = newSession(dm)
	return s
}

func post(s *Server, path, body string) *httptest.ResponseRecorder {
	var rev string
	parts := strings.Split(path, "/")
	if len(parts) > 6 && s.sessions[parts[4]] != nil {
		rev = s.sessions[parts[4]].revisions[parts[6]]
	}
	return request(s, "POST", path, body, rev)
}

func request(s *Server, method, path, body, rev string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("If-Match", rev)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, r)
	return w
}

const gradePath = "/api/v1/assignments/HW9/student/0003/submit"
const initialGrade = `{"grades":{"Q1":0,"Q2":15},"comments":"first"}`

func TestFailedWritePreservesGradeAndFlag(t *testing.T) {
	s := fixture(t)
	if w := post(s, gradePath, initialGrade); w.Code != 200 {
		t.Fatal(w.Body)
	}
	original := s.sessions["HW9"].dm.CSVPath
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	s.sessions["HW9"].dm.CSVPath = s.sessions["HW9"].dm.OutputDir // cannot replace a directory
	for path, body := range map[string]string{gradePath: `{"grades":{"Q1":7},"comments":"second"}`, "/api/v1/assignments/HW9/student/0003/flag": `{"flagged":true}`} {
		if w := post(s, path, body); w.Code < 400 {
			t.Errorf("%s returned %d", path, w.Code)
		}
	}
	st := s.sessions["HW9"].dm.Students[0]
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
	s.sessions["HW9"].dm.ExcelPath = s.sessions["HW9"].dm.OutputDir
	w := post(s, gradePath, initialGrade)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "report_error") {
		t.Fatal(w.Code, w.Body)
	}
	dm, setup := manager.NewDataManager(s.sessions["HW9"].dm.AssignmentDir)
	if setup || dm.Students[0].TotalScore != 15 {
		t.Error("CSV commit missing")
	}
}

func TestCorruptSnapshotDoesNotGetRewritten(t *testing.T) {
	s := fixture(t)
	const broken = "a,b,c\n\"unfinished"
	if err := os.WriteFile(s.sessions["HW9"].dm.CSVPath, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	dm, _ := manager.NewDataManager(s.sessions["HW9"].dm.AssignmentDir)
	got, err := os.ReadFile(s.sessions["HW9"].dm.CSVPath)
	if dm != nil || err != nil || string(got) != broken {
		t.Fatal("opened or overwrote unreadable state")
	}
}
