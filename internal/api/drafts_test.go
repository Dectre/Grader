package api

import (
	"encoding/json"
	"testing"

	"grader/internal/manager"
)

func TestDraftRecoveryAndConflicts(t *testing.T) {
	s := fixture(t)
	const path = "/api/v1/assignments/HW9/student/0003/draft"
	session := s.sessions["HW9"]
	student := session.findStudent("0003")
	base := session.draftBase(student)
	save := func(expected, base string) string {
		t.Helper()
		body, err := json.Marshal(map[string]any{"expected": expected, "base": base, "grades": map[string]any{"Q1": 7, "Q2": ""}, "comments": "preview"})
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	if w := post(s, path, save("", base)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(s, path, save("", base)); w.Code != 409 {
		t.Fatal("draft lost", w.Code)
	}
	if student.IsSubmitted || student.Grades["Q1"] != "" {
		t.Fatal("draft changed final grade")
	}
	dm, setup := manager.NewDataManager(session.dm.AssignmentDir)
	if dm == nil || setup {
		t.Fatal("reopen failed")
	}
	s.sessions["HW9"] = newSession(dm)
	draft, err := dm.ReadDraft("0003")
	if err != nil || draft == nil || draft.Base != base || draft.Grades["Q1"] != 7.0 {
		t.Fatal("draft missing", draft, err)
	}
	if w := post(s, gradePath, initialGrade); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(s, path, save(draft.ID, base)); w.Code != 409 {
		t.Fatal("stale draft accepted", w.Code)
	}
	if w := post(s, path, `{"expected":"other","discard":true}`); w.Code != 409 {
		t.Fatal(w.Code)
	}
	body, _ := json.Marshal(map[string]any{"expected": draft.ID, "discard": true})
	if w := post(s, path, string(body)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	draft, err = dm.ReadDraft("0003")
	if draft != nil || err != nil {
		t.Fatal(draft, err)
	}
}
