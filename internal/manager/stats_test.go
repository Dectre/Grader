package manager

import (
	"grader/internal/models"
	"testing"
)

func TestCompletedTotalsOnly(t *testing.T) {
	b := newExcelBuilder([]string{"Q1", "Q2"}, 5)
	b.initFile()
	defer b.xf.Close()
	b.writeQuestionHeaders()
	b.writeTotalStatFormulas()
	b.writeStudentRows([]*models.Student{
		{FullyGraded: true, Grades: map[string]any{"Q1": 0.0, "Q2": 15.0}},
		{Grades: map[string]any{"Q1": 7.0}},
		{NotSubmitted: true},
		{FullyGraded: true, Grades: map[string]any{"Q1": 10.0, "Q2": 20.0}},
		{},
	})
	for cell, want := range map[string]string{"F2": "2", "F3": "22.5", "F4": "22.5", "F5": "30", "F6": "15", "F10": "0"} {
		got, err := b.xf.CalcCellValue(b.sheet, cell)
		if err != nil || got != want {
			t.Errorf("%s: got %q %v, want %s", cell, got, err, want)
		}
	}
}
