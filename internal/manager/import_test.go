package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInputValidation(t *testing.T) {
	for _, test := range []struct {
		kind, data string
		ok         bool
	}{
		{"students", bom + "نام,نام خانوادگی,نام کاربری\nیک,دو,0001", true},
		{"students", "Username,First name,Last name\n0001,A,B", true},
		{"students", "Username,First name,Last name\n0001,A", false},
		{"students", "Username,First name,Last name\n001,A,B\n001,C,D", false},
		{"students", "Username,First name,Last name,نام\n001,A,B,C", false},
		{"students", "First name,Last name\nA,B", false},
		{"rubric", "سؤال,بارم\nالف,10", true},
		{"rubric", "Question,Max Grade\nQ,NaN", false},
		{"rubric", "Question,Max Grade\nQ,0", false},
		{"rubric", "Question,Max Grade\nQ,2\nQ,2", false},
		{"rubric", "Question,Max Grade\nDescription,2", false},
	} {
		_, err := parseInput(test.kind, strings.NewReader(test.data))
		if (err == nil) != test.ok {
			t.Errorf("%q: %v", test.data, err)
		}
	}
}

func TestPreviewAndGradeProtection(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "Data")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	input := []byte("Question,Max Grade\nQ,10")
	if n, err := ImportCSV(root, "rubric", input, true); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	file := filepath.Join(data, "rubric.csv")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("preview wrote the file")
	}
	if _, err := ImportCSV(root, "rubric", input, false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "output"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "output/grades.csv"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportCSV(root, "rubric", []byte("Question,Max Grade\nB,5"), false); err == nil {
		t.Fatal("overwrote graded rubric")
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != string(input) {
		t.Fatal("input changed")
	}
}
