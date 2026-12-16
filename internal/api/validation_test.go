package api

import (
	"bytes"
	"grader/internal/manager"
	"os"
	"testing"
)

func TestRejectedGradeKeepsReports(t *testing.T) {
	s := fixture(t)
	if w := post(s, gradePath, initialGrade); w.Code != 200 {
		t.Fatal(w.Body)
	}
	read := func(path string) []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	csv, xlsx := read(s.sessions["HW9"].dm.CSVPath), read(s.sessions["HW9"].dm.ExcelPath)
	for name, body := range map[string]string{
		"99 out of 10":          `{"grades":{"Q1":99}}`,
		"unknown key makes 110": `{"grades":{"Q1":10,"extra":100}}`,
		"negative":              `{"grades":{"Q2":-1}}`,
		"not numeric":           `{"grades":{"Q1":"NaN"}}`,
		"null":                  `{"grades":{"Q1":null}}`,
		"bool":                  `{"grades":{"Q1":true}}`,
		"absent with marks":     `{"grades":{"Q1":4},"not_submitted":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			if w := post(s, gradePath, body); w.Code != 422 {
				t.Errorf("status %d", w.Code)
			}
			if s.sessions["HW9"].dm.Students[0].TotalScore != 15 || !bytes.Equal(csv, read(s.sessions["HW9"].dm.CSVPath)) || !bytes.Equal(xlsx, read(s.sessions["HW9"].dm.ExcelPath)) {
				t.Error("changed committed data")
			}
		})
	}
	if w := post(s, "/api/v1/assignments/HW9/student/unknown/submit", initialGrade); w.Code != 404 {
		t.Error(w.Code)
	}
}

func TestPatchPreservesZeroPrecisionAndComment(t *testing.T) {
	s := fixture(t)
	for _, body := range []string{initialGrade, `{"grades":{"Q2":7.123456}}`} {
		if w := post(s, gradePath, body); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	dm, setup := manager.NewDataManager(s.sessions["HW9"].dm.AssignmentDir)
	if dm == nil || setup {
		t.Fatal("reload")
	}
	st := dm.Students[0]
	if st.TotalScore != 7.123456 || st.Grades["Q1"] != 0.0 || st.Description != "first" || !st.FullyGraded {
		t.Fatal(st)
	}
	if w := post(s, gradePath, `{"grades":{"Q2":""}}`); w.Code != 200 || s.sessions["HW9"].dm.Students[0].FullyGraded {
		t.Fatal("clear")
	}
}
