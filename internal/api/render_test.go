package api

import (
	"strings"
	"testing"
)

func TestPrintEncodesImportedText(t *testing.T) {
	session := fixture(t).sessions["HW9"]
	st := session.dm.Students[0]
	st.Name = "<em>Sample</em>"
	st.Description = "خط اول\n<em>line two</em>"
	session.dm.Questions[0] = "<em>Q</em>"
	html := session.renderStatRows() + session.renderStudentRows()
	if strings.Contains(html, "<em>") || strings.Count(html, "&lt;em&gt;") != 3 {
		t.Fatal("imported text was interpreted as markup")
	}
}
