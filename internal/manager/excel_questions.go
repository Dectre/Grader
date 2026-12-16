package manager

import (
	"fmt"
	"slices"

	"github.com/xuri/excelize/v2"
)

const questionSheetDataRow = 3

var questionSheetColumns = []string{"First Name", "Last Name", "Student ID", "Grade", "Question Note"}

func questionSheetName(index int) string {
	return fmt.Sprintf("Q%d", index+1)
}

func (dm *DataManager) writeQuestionSheets(xf *excelize.File) error {
	headerStyle, err := xf.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"254563"}, Pattern: 1},
	})
	if err != nil {
		return err
	}
	noteStyle, err := xf.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
	if err != nil {
		return err
	}
	for i, question := range dm.Questions {
		sheet := questionSheetName(i)
		if _, err := xf.NewSheet(sheet); err != nil {
			return err
		}
		title := []string{"Question", question}
		if err := xf.SetSheetRow(sheet, "A1", &title); err != nil {
			return err
		}
		if err := xf.MergeCell(sheet, "B1", "E1"); err != nil {
			return err
		}
		if err := xf.SetSheetRow(sheet, "A2", &questionSheetColumns); err != nil {
			return err
		}
		if err := xf.SetCellStyle(sheet, "A2", "E2", headerStyle); err != nil {
			return err
		}
		if err := xf.SetColWidth(sheet, "A", "C", colWidthIdentity); err != nil {
			return err
		}
		if err := xf.SetColWidth(sheet, "D", "D", colWidthCheck); err != nil {
			return err
		}
		if err := xf.SetColWidth(sheet, "E", "E", colWidthDesc+15); err != nil {
			return err
		}
		if err := xf.SetPanes(sheet, &excelize.Panes{
			Freeze: true, YSplit: questionSheetDataRow - 1, TopLeftCell: "A3", ActivePane: "bottomLeft",
		}); err != nil {
			return err
		}
		for row, student := range dm.Students {
			values := []any{student.Name, student.Surname, student.ID, excelGrade(student, question), student.QuestionNotes[question]}
			if err := xf.SetSheetRow(sheet, fmt.Sprintf("A%d", row+questionSheetDataRow), &values); err != nil {
				return err
			}
		}
		if len(dm.Students) > 0 {
			lastRow := questionSheetDataRow + len(dm.Students) - 1
			if err := xf.SetCellStyle(sheet, "E3", fmt.Sprintf("E%d", lastRow), noteStyle); err != nil {
				return err
			}
		}
	}
	return nil
}

func (dm *DataManager) recoverQuestionSheets(xf *excelize.File) error {
	const legacy = "Question Notes"
	index, err := xf.GetSheetIndex(legacy)
	if err != nil {
		return err
	}
	if index >= 0 {
		return dm.recoverLegacyQuestionNotes(xf, legacy)
	}

	found := 0
	for i, question := range dm.Questions {
		sheet := questionSheetName(i)
		index, err := xf.GetSheetIndex(sheet)
		if err != nil {
			return err
		}
		if index < 0 {
			continue
		}
		rows, err := xf.GetRows(sheet, excelize.Options{RawCellValue: true})
		if err != nil {
			return err
		}
		if len(rows) == 0 || len(rows[0]) == 0 || rows[0][0] != "Question" {
			continue
		}
		if len(rows) != len(dm.Students)+questionSheetDataRow-1 ||
			len(rows[0]) < 2 || rows[0][1] != question || !slices.Equal(rows[1], questionSheetColumns) {
			return fmt.Errorf("invalid question worksheet %s", sheet)
		}
		found++
		seen := make(map[string]bool, len(dm.Students))
		for _, row := range rows[questionSheetDataRow-1:] {
			if len(row) < 3 || len(row) > len(questionSheetColumns) {
				return fmt.Errorf("invalid student row in worksheet %s", sheet)
			}
			id := row[2]
			student := dm.StudentByID(id)
			if student == nil || seen[id] {
				return fmt.Errorf("invalid or duplicate student %s in worksheet %s", id, sheet)
			}
			seen[id] = true
			if len(row) == len(questionSheetColumns) && row[4] != "" {
				if err := dm.restoreQuestionNote(id, question, row[4]); err != nil {
					return err
				}
				student.IsSubmitted = true
			}
		}
	}
	if found > 0 && found != len(dm.Questions) {
		return fmt.Errorf("incomplete question worksheets")
	}
	return nil
}

func (dm *DataManager) recoverLegacyQuestionNotes(xf *excelize.File, sheet string) error {
	rows, err := xf.GetRows(sheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return err
	}
	if len(rows) == 0 || !slices.Equal(rows[0], []string{"Student ID", "Question", "Note"}) {
		return fmt.Errorf("unrecognized question notes worksheet")
	}
	for _, row := range rows[1:] {
		if len(row) != 3 {
			return fmt.Errorf("invalid row in question notes worksheet")
		}
		if err := dm.restoreQuestionNote(row[0], row[1], row[2]); err != nil {
			return err
		}
		dm.StudentByID(row[0]).IsSubmitted = true
	}
	return nil
}
