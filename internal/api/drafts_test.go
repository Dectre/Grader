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

func TestQuestionNotesPersistAndKeepDrafts(t *testing.T) {
	server := fixture(t)
	st := server.sessions["HW9"].findStudent("0003")
	if w := post(server, gradePath, `{"grades":{},"question_notes":{"unknown":"wrong"}}`); w.Code != 422 {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(server, gradePath, `{"grades":{"Q1":7},"comments":"General","question_notes":{"Q1":"First","Q2":"Second"}}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	session := server.sessions["HW9"]
	if st.IsSubmitted {
		t.Fatal("save mutated the previous row")
	}
	st = session.findStudent("0003")
	const draftPath = "/api/v1/assignments/HW9/student/0003/draft"
	body, err := json.Marshal(map[string]any{
		"base": session.draftBase(st), "grades": st.Grades, "comments": st.Description,
		"question_notes": map[string]string{"Q1": "Changed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := post(server, draftPath, string(body)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	dm, _ := manager.NewDataManager(session.dm.AssignmentDir)
	if dm == nil {
		t.Fatal("could not reopen assignment")
	}
	session = newSession(dm)
	st = session.findStudent("0003")
	if st.Description != "General" || st.QuestionNotes["Q1"] != "First" || st.QuestionNotes["Q2"] != "Second" {
		t.Fatal(st)
	}
	draft, err := session.readDraft(st)
	if err != nil || draft == nil || draft.QuestionNotes["Q1"] != "Changed" {
		t.Fatal(draft, err)
	}
	server.sessions["HW9"] = session
	if w := post(server, gradePath, `{"grades":{},"question_notes":{"Q1":""}}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	st = session.findStudent("0003")
	if st.QuestionNotes["Q1"] != "" || st.QuestionNotes["Q2"] != "Second" || st.Grades["Q1"] != 7.0 || st.Description != "General" {
		t.Fatal(st)
	}
}
