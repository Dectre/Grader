package manager

import (
	"grader/internal/models"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyUniqueDocumentEvidence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		files     []string
		duplicate bool
		want      string
	}{
		{"exact ID", []string{"0003__answer.pdf"}, true, "0003__answer.pdf"},
		{"partial ID", []string{"10003.pdf"}, false, ""},
		{"homonyms", []string{"علی_کیان.pdf"}, true, ""},
		{"normalized", []string{"علي_كيان_512_assignsubmission_file_work.pdf"}, false, "علي_كيان_512_assignsubmission_file_work.pdf"},
		{"two documents", []string{"0003__a.pdf", "0003__b.pdf"}, false, ""},
		{"conflicting evidence", []string{"Sara_Test_0003.pdf"}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("sample"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			first := &models.Student{ID: "0003", Name: "علی", Surname: "کیان"}
			second := &models.Student{ID: "0001", Name: "Sara", Surname: "Test"}
			if tc.duplicate {
				second.Name, second.Surname = first.Name, first.Surname
			}
			dm := &DataManager{PDFDir: dir, Students: []*models.Student{first, second}}
			if err := dm.matchDocuments(); err != nil {
				t.Fatal(err)
			}
			if first.HasPDF != (tc.want != "") || first.HasPDF && filepath.Base(first.PDFPath) != tc.want || second.HasPDF {
				t.Fatal("incorrect attachment")
			}
		})
	}
}
