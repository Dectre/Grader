package api

import (
	"os"
	"testing"

	"github.com/xuri/excelize/v2"
	"grader/internal/manager"
)

func TestWorkbookRecovery(t *testing.T) {
	s := fixture(t)
	dm, _ := manager.NewDataManager("Assignments/HW9")
	if w := post(s, gradePath, `{"grades":{"Q1":7,"Q2":0},"comments":"line one\nline two"}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	f, err := excelize.OpenFile(dm.ExcelPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheet := f.GetSheetName(0)
	for _, cell := range []string{"F8", "D3", "F4"} {
		if formula, err := f.GetCellFormula(sheet, cell); err != nil || formula == "" {
			t.Error(cell, formula, err)
		}
	}
	if style, err := f.GetCellStyle(sheet, "G8"); err != nil || style == 0 {
		t.Error(style, err)
	}
	if checks, err := f.GetDataValidations(sheet); err != nil || len(checks) == 0 {
		t.Error(checks, err)
	}
	if formats, err := f.GetConditionalFormats(sheet); err != nil || len(formats) == 0 {
		t.Error(formats, err)
	}
	if err = os.Remove(dm.CSVPath); err != nil {
		t.Fatal(err)
	}
	recovered, _ := manager.NewDataManager(dm.AssignmentDir)
	if recovered == nil {
		t.Fatal("failed to open workbook")
	}
	st := recovered.Students[0]
	if !st.IsSubmitted || !st.FullyGraded || st.TotalScore != 7 || st.Grades["Q2"] != 0.0 || st.Description != "line one\nline two" {
		t.Errorf("recovered %+v", st)
	}
	if recovered.Students[1].IsSubmitted {
		t.Error("empty student marked submitted")
	}
	if _, err = os.Stat(dm.CSVPath); !os.IsNotExist(err) {
		t.Fatal("opening created a new snapshot")
	}
	if err = f.SetCellValue(sheet, "D8", 99); err != nil {
		t.Fatal(err)
	}
	if err = f.Save(); err != nil {
		t.Fatal(err)
	}
	if bad, _ := manager.NewDataManager(dm.AssignmentDir); bad != nil {
		t.Fatal("out-of-range grade recovered")
	}
}
