package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func benchmarkAssignment(b *testing.B, count int) string {
	b.Helper()
	root := b.TempDir()
	data := filepath.Join(root, "Data")
	if err := os.MkdirAll(data, 0700); err != nil {
		b.Fatal(err)
	}
	var roster, rubric strings.Builder
	fmt.Fprintln(&roster, "First Name,Last Name,Username")
	fmt.Fprintln(&rubric, "Question,Max Grade")
	for i := range count {
		fmt.Fprintf(&roster, "Test,Student,%05d\n", i+1)
	}
	for i := range 10 {
		fmt.Fprintf(&rubric, "Question %d,10\n", i+1)
	}
	for name, content := range map[string]string{"students.csv": roster.String(), "rubric.csv": rubric.String()} {
		if err := os.WriteFile(filepath.Join(data, name), []byte(content), 0600); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

var checkedStudent string

func BenchmarkAssignment(b *testing.B) {
	for _, count := range []int{50, 200, 1000} {
		for _, operation := range []string{"open", "lookup", "save", "flag", "excel"} {
			b.Run(fmt.Sprintf("%d/%s", count, operation), func(b *testing.B) {
				root := benchmarkAssignment(b, count)
				dm, setup := NewDataManager(root)
				if dm == nil || setup {
					b.Fatal("fixture setup failed")
				}
				last := fmt.Sprintf("%05d", count)
				marks := map[string]any{"Question 1": 5.0}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var err error
					switch operation {
					case "open":
						if reopened, _ := NewDataManager(root); reopened == nil {
							b.Fatal("reopen failed")
						}
					case "lookup":
						checkedStudent = dm.StudentByID(last).ID
					case "save":
						err = dm.SaveGrade(last, marks, nil, nil)
					case "flag":
						err = dm.SetFlag(last, i%2 == 0)
					case "excel":
						err = dm.WriteExcelReport()
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
