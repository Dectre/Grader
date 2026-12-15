package manager

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBulkImportNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	const pdf = "%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		count int
	}{
		{"two in one folder", map[string]string{"student/a.pdf": pdf, "student/b.pdf": pdf, "notes.txt": "ignore"}, 2},
		{"invalid document", map[string]string{"valid.pdf": pdf, "bad.pdf": "bad"}, 0},
		{"invalid path", map[string]string{"../wrong.pdf": pdf}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := t.TempDir()
			zpath := filepath.Join(dir, "batch.zip")
			f, err := os.Create(zpath)
			if err != nil {
				t.Fatal(err)
			}
			z := zip.NewWriter(f)
			for name, content := range tc.files {
				w, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write([]byte(content)); err != nil {
					t.Fatal(err)
				}
			}
			if err = z.Close(); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			n, err := ImportZipToPDFs(zpath, target)
			if n != tc.count || (err == nil) != (tc.count > 0) {
				t.Error(n, err)
			}
			files, err := os.ReadDir(target)
			if err != nil || len(files) != tc.count {
				t.Error(len(files), err)
			}
			if len(files) > 0 {
				name := files[0].Name()
				if err := SavePDFToDir(strings.NewReader("%PDF-1.7\nnew\n%%EOF"), target, name); err == nil {
					t.Error("original overwritten")
				}
				content, err := os.ReadFile(filepath.Join(target, name))
				if err != nil || string(content) != pdf {
					t.Fatal("original changed")
				}
			}
		})
	}
}
