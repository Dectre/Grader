package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"grader/internal/manager"
)

func TestDocumentLinkSurvivesReopenAndRejectsChangedPDF(t *testing.T) {
	s := fixture(t)
	dm := s.sessions["HW9"].dm
	const root = "/api/v1/assignments/HW9"
	const first = root + "/student/0003"
	const other = root + "/student/0001"
	const name = "unmatched.pdf"
	const original = "%PDF-1.4\noriginal\n%%EOF"
	filename := filepath.Join(dm.PDFDir, name)
	if err := os.WriteFile(filename, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	options := request(s, "GET", first+"/documents", "", "")
	if options.Code != 200 {
		t.Fatal(options.Body)
	}
	preview := request(s, "GET", first+"/document-preview?name="+name, "", "")
	version := preview.Header().Get("X-Document-Version")
	if preview.Code != 200 || preview.Body.String() != original || len(version) != 64 {
		t.Fatal(preview.Code, preview.Body)
	}
	body, _ := json.Marshal(manager.DocumentChoice{Name: name, Version: version})
	oldRevision := s.sessions["HW9"].revisions["0003"]
	response := post(s, first+"/document", string(body))
	if response.Code != 200 || response.Header().Get("ETag") == oldRevision {
		t.Fatal(response.Code, response.Body)
	}
	if w := request(s, "POST", first+"/submit", initialGrade, oldRevision); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := post(s, other+"/document", string(body)); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	reopened, setup := manager.NewDataManager(dm.AssignmentDir)
	if reopened == nil || setup || !reopened.Students[0].HasPDF || reopened.Students[1].HasPDF {
		t.Fatal("link did not survive reopen")
	}
	s.sessions["HW9"] = newSession(reopened)
	if w := request(s, "GET", root+"/pdf/0003", "", ""); w.Code != 200 || w.Body.String() != original {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(s, first+"/submit", initialGrade); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if err := os.WriteFile(filename, []byte("%PDF-1.4\nchanged\n%%EOF"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "GET", root+"/pdf/0003", "", ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := post(s, first+"/submit", initialGrade); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := post(s, first+"/document", string(body)); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := post(s, first+"/document", `{"name":""}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	reopened, setup = manager.NewDataManager(dm.AssignmentDir)
	if reopened == nil || setup || reopened.Students[0].HasPDF || reopened.Students[0].Grades["Q2"] != 15.0 {
		t.Fatal("detach lost grades or retained document")
	}
	if _, err := os.Stat(filename); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitDetachDisablesAutomaticMatching(t *testing.T) {
	s := fixture(t)
	dm := s.sessions["HW9"].dm
	if err := os.WriteFile(filepath.Join(dm.PDFDir, "0003.pdf"), []byte("%PDF-1.4\n%%EOF"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, _ := manager.NewDataManager(dm.AssignmentDir)
	if !reopened.Students[0].HasPDF {
		t.Fatal("test PDF was not auto-matched")
	}
	if err := reopened.ChangeDocument("0003", manager.DocumentChoice{}); err != nil {
		t.Fatal(err)
	}
	reopened, _ = manager.NewDataManager(dm.AssignmentDir)
	if reopened.Students[0].HasPDF {
		t.Fatal("explicitly detached PDF was reattached")
	}
}
