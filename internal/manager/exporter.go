package manager

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"github.com/xuri/excelize/v2"
	"grader/internal/models"
)

const (
	sheetName   = "Sheet1"
	defaultFont = "Vazirmatn"
	fontSize    = 11

	dataStartRow     = 8
	firstQuestionCol = 4

	checkOn  = "☑"
	checkOff = "☐"

	borderThin  = 1
	borderThick = 5
	borderColor = "000000"

	colWidthIdentity = 18
	colWidthGrade    = 12
	colWidthDesc     = 50
	colWidthCheck    = 14
	colWidthFlag     = 12
)

type ExcelBuilder struct {
	xf           *excelize.File
	sheet        string
	dataStartRow int
	maxR         int
	maxC         int
	nsColIdx     int
	nsColName    string
	descColIdx   int
	descColName  string
	fgColIdx     int
	fgColName    string
	flagColIdx   int
	flagColName  string
	totColIdx    int
	totColName   string
	questions    []string
	stylesCache  map[string]int
}

func (dm *DataManager) writeCSVReport() error {
	return snapshot(dm.CSVPath, func(dst io.Writer) error {
		if _, err := io.WriteString(dst, bom); err != nil {
			return err
		}
		writer := csv.NewWriter(dst)
		if err := dm.writeCSVHeader(writer); err != nil {
			return err
		}
		for _, s := range dm.Students {
			if err := dm.writeCSVRow(writer, s); err != nil {
				return err
			}
		}
		writer.Flush()
		return writer.Error()
	})
}

func (dm *DataManager) writeCSVHeader(w *csv.Writer) error {
	header := []string{"First Name", "Last Name", "Student ID"}
	header = append(header, dm.Questions...)
	header = append(header, "Total Score", "Description", "Not Submitted", "Fully Graded", "Flagged", "_Submitted", dm.questionNotesColumn())
	return w.Write(header)
}

func (dm *DataManager) writeCSVRow(w *csv.Writer, s *models.Student) error {
	row := []string{s.Name, s.Surname, s.ID}
	for _, q := range dm.Questions {
		if val, ok := s.Grades[q].(float64); ok {
			row = append(row, strconv.FormatFloat(val, 'f', -1, 64))
		} else {
			row = append(row, "")
		}
	}
	row = append(row, dm.studentTotalCSV(s))
	row = append(row, s.Description)
	row = append(row, fmt.Sprintf("%t", s.NotSubmitted))
	row = append(row, fmt.Sprintf("%t", s.FullyGraded))
	row = append(row, fmt.Sprintf("%t", s.Flagged))
	row = append(row, fmt.Sprintf("%t", s.IsSubmitted))
	notes := ""
	if len(s.QuestionNotes) > 0 {
		encoded, err := json.Marshal(s.QuestionNotes)
		if err != nil {
			return err
		}
		notes = string(encoded)
	}
	return w.Write(append(row, notes))
}

func (dm *DataManager) studentTotalCSV(s *models.Student) string {
	if s.NotSubmitted {
		return "0.00"
	}
	if s.FullyGraded {
		return strconv.FormatFloat(s.TotalScore, 'f', -1, 64)
	}
	return ""
}

func (dm *DataManager) WriteExcelReport() error {
	b := newExcelBuilder(dm.Questions, len(dm.Students))
	b.initFile()
	b.writeQuestionHeaders()
	b.writeMetaHeaders()
	b.writeDataTableHeaders()
	b.writeQuestionStatFormulas()
	b.writeTotalStatFormulas()
	b.writeStudentRows(dm.Students)
	b.setColumnWidths()
	b.addCheckboxValidation()
	b.applyCellStyles()
	b.configurePanes()
	return replaceFile(dm.ExcelPath, func(dst io.Writer) (err error) {
		defer func() {
			if closeErr := b.xf.Close(); err == nil {
				err = closeErr
			}
		}()
		if err := dm.writeQuestionSheets(b.xf); err != nil {
			return err
		}
		if len(dm.Students) > 0 {
			style, err := b.xf.NewConditionalStyle(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Color: []string{"FFFF00"}, Pattern: 1}})
			if err != nil {
				return err
			}
			if err = b.xf.SetConditionalFormat(b.sheet, b.flagSqref(), []excelize.ConditionalFormatOptions{
				{Type: "formula", Criteria: b.flagFormula(), Format: &style},
			}); err != nil {
				return err
			}
		}
		return b.xf.Write(dst)
	})
}

func newExcelBuilder(questions []string, studentCount int) *ExcelBuilder {
	maxR := dataStartRow + studentCount - 1
	if studentCount == 0 {
		maxR = dataStartRow
	}
	exHeaders := append(append([]string{"First Name", "Last Name", "Student ID"}, questions...),
		"Total Score", "Description", "Not Submitted", "Fully Graded", "Flagged")
	maxC := len(exHeaders)
	return &ExcelBuilder{
		sheet:        sheetName,
		dataStartRow: dataStartRow,
		maxR:         maxR,
		maxC:         maxC,
		nsColIdx:     maxC - 2,
		descColIdx:   maxC - 3,
		fgColIdx:     maxC - 1,
		flagColIdx:   maxC,
		totColIdx:    maxC - 4,
		questions:    questions,
		stylesCache:  make(map[string]int),
	}
}

func (b *ExcelBuilder) initFile() {
	b.xf = excelize.NewFile()
	b.xf.SetDefaultFont(defaultFont)
	b.nsColName, _ = excelize.ColumnNumberToName(b.nsColIdx)
	b.descColName, _ = excelize.ColumnNumberToName(b.descColIdx)
	b.fgColName, _ = excelize.ColumnNumberToName(b.fgColIdx)
	b.flagColName, _ = excelize.ColumnNumberToName(b.flagColIdx)
	b.totColName, _ = excelize.ColumnNumberToName(b.totColIdx)
}

func (b *ExcelBuilder) writeQuestionHeaders() {
	for i, q := range b.questions {
		colName, _ := excelize.ColumnNumberToName(i + firstQuestionCol)
		b.xf.SetCellValue(b.sheet, fmt.Sprintf("%s1", colName), q)
	}
	b.xf.SetCellValue(b.sheet, b.totColName+"1", "Total Score")
	b.xf.SetCellValue(b.sheet, b.nsColName+"1", "Not Submitted")
	b.xf.SetCellValue(b.sheet, b.descColName+"1", "Description")
	b.xf.SetCellValue(b.sheet, b.fgColName+"1", "Fully Graded")
	b.xf.SetCellValue(b.sheet, b.flagColName+"1", "Flagged")
}

func (b *ExcelBuilder) writeMetaHeaders() {
	b.xf.MergeCell(b.sheet, "A2", "C2")
	b.xf.SetCellValue(b.sheet, "A2", "Graded Count")
	for i, label := range []string{"Mean", "Median", "Max", "Min"} {
		row := i + 3
		b.xf.MergeCell(b.sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row))
		b.xf.SetCellValue(b.sheet, fmt.Sprintf("A%d", row), label)
	}
}

func (b *ExcelBuilder) writeDataTableHeaders() {
	b.xf.SetCellValue(b.sheet, "A7", "First Name")
	b.xf.SetCellValue(b.sheet, "B7", "Last Name")
	b.xf.SetCellValue(b.sheet, "C7", "Student ID")
}

func (b *ExcelBuilder) writeQuestionStatFormulas() {
	for i := range b.questions {
		colName, _ := excelize.ColumnNumberToName(i + firstQuestionCol)
		dr := b.dataRange(colName)
		b.xf.SetCellFormula(b.sheet, colName+"2", fmt.Sprintf("=COUNT(%s)", dr))
		b.xf.SetCellFormula(b.sheet, colName+"3", fmt.Sprintf("=IFERROR(AVERAGE(%s), 0)", dr))
		b.xf.SetCellFormula(b.sheet, colName+"4", fmt.Sprintf("=IFERROR(MEDIAN(%s), 0)", dr))
		b.xf.SetCellFormula(b.sheet, colName+"5", fmt.Sprintf("=IFERROR(MAX(%s), 0)", dr))
		b.xf.SetCellFormula(b.sheet, colName+"6", fmt.Sprintf("=IFERROR(MIN(%s), 0)", dr))
	}
}

func (b *ExcelBuilder) writeTotalStatFormulas() {
	if len(b.questions) == 0 {
		return
	}
	// A hidden numeric range avoids implicit intersection of array formulas
	// in desktop Excel. Absent rows still display zero in the visible total.
	helper, _ := excelize.ColumnNumberToName(b.maxC + 1)
	b.xf.SetCellStr(b.sheet, helper+"1", "_CompletedTotal")
	b.xf.SetColVisible(b.sheet, helper, false)
	for row := b.dataStartRow; row <= b.maxR; row++ {
		formula := fmt.Sprintf(`=IF(%s%d="%s","",IF(%s%d="%s",%s%d,""))`,
			b.nsColName, row, checkOn, b.fgColName, row, checkOn, b.totColName, row)
		b.xf.SetCellFormula(b.sheet, fmt.Sprintf("%s%d", helper, row), formula)
	}
	for i, fn := range []string{"COUNT", "AVERAGE", "MEDIAN", "MAX", "MIN"} {
		cell := fmt.Sprintf("%s%d", b.totColName, i+2)
		b.xf.SetCellFormula(b.sheet, cell, fmt.Sprintf("=IFERROR(%s(%s),0)", fn, b.dataRange(helper)))
	}
}

func (b *ExcelBuilder) dataRange(colName string) string {
	return fmt.Sprintf("%s%d:%s%d", colName, b.dataStartRow, colName, b.maxR)
}

func (b *ExcelBuilder) writeStudentRows(students []*models.Student) {
	for rIdx, s := range students {
		b.writeStudentRow(rIdx+b.dataStartRow, s)
	}
}

func (b *ExcelBuilder) writeStudentRow(row int, s *models.Student) {
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("A%d", row), s.Name)
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("B%d", row), s.Surname)
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("C%d", row), s.ID)
	for i, q := range b.questions {
		colName, _ := excelize.ColumnNumberToName(i + firstQuestionCol)
		cell := fmt.Sprintf("%s%d", colName, row)
		b.xf.SetCellValue(b.sheet, cell, excelGrade(s, q))
	}
	b.writeStudentFlags(row, s)
	b.writeStudentTotalFormula(row)
}

func excelGrade(student *models.Student, question string) any {
	if mark, ok := student.Grades[question].(float64); ok && !student.NotSubmitted {
		return mark
	}
	return ""
}

func (b *ExcelBuilder) writeStudentFlags(row int, s *models.Student) {
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("%s%d", b.nsColName, row), checkSymbol(s.NotSubmitted))
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("%s%d", b.descColName, row), s.Description)
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("%s%d", b.fgColName, row), checkSymbol(s.FullyGraded))
	b.xf.SetCellValue(b.sheet, fmt.Sprintf("%s%d", b.flagColName, row), checkSymbol(s.Flagged))
}

func checkSymbol(checked bool) string {
	if checked {
		return checkOn
	}
	return checkOff
}

func (b *ExcelBuilder) writeStudentTotalFormula(row int) {
	if len(b.questions) == 0 {
		return
	}
	firstQ, _ := excelize.ColumnNumberToName(firstQuestionCol)
	lastQ, _ := excelize.ColumnNumberToName(firstQuestionCol - 1 + len(b.questions))
	formula := fmt.Sprintf(`=IF(%s%d="%s", 0, IF(%s%d="%s", SUM(%s%d:%s%d), ""))`,
		b.nsColName, row, checkOn, b.fgColName, row, checkOn, firstQ, row, lastQ, row)
	b.xf.SetCellFormula(b.sheet, fmt.Sprintf("%s%d", b.totColName, row), formula)
}

func (b *ExcelBuilder) setColumnWidths() {
	b.xf.SetColWidth(b.sheet, "A", "C", colWidthIdentity)
	for c := firstQuestionCol; c < b.descColIdx; c++ {
		colName, _ := excelize.ColumnNumberToName(c)
		b.xf.SetColWidth(b.sheet, colName, colName, colWidthGrade)
	}
	b.xf.SetColWidth(b.sheet, b.descColName, b.descColName, colWidthDesc)
	b.xf.SetColWidth(b.sheet, b.nsColName, b.nsColName, colWidthCheck)
	b.xf.SetColWidth(b.sheet, b.fgColName, b.fgColName, colWidthCheck)
	b.xf.SetColWidth(b.sheet, b.flagColName, b.flagColName, colWidthFlag)
}

func (b *ExcelBuilder) addCheckboxValidation() {
	dv := excelize.NewDataValidation(true)
	dv.SetSqref(fmt.Sprintf("%s%d:%s%d", b.nsColName, b.dataStartRow, b.flagColName, b.maxR))
	if err := dv.SetDropList([]string{checkOff, checkOn}); err == nil {
		b.xf.AddDataValidation(b.sheet, dv)
	}
}

func (b *ExcelBuilder) applyCellStyles() {
	for r := 1; r <= b.maxR; r++ {
		for c := 1; c <= b.maxC; c++ {
			styleID := b.computeCellStyle(r, c)
			colName, _ := excelize.ColumnNumberToName(c)
			b.xf.SetCellStyle(b.sheet, fmt.Sprintf("%s%d", colName, r), fmt.Sprintf("%s%d", colName, r), styleID)
		}
	}
}

func (b *ExcelBuilder) computeCellStyle(row, col int) int {
	bold := row <= 7
	isDesc := col == b.descColIdx
	align := b.cellAlignment(row, isDesc)
	top, bottom, left, right := b.cellBorders(row, col)
	key := fmt.Sprintf("%v_%v_%d_%d_%d_%d", bold, isDesc, top, bottom, left, right)
	if sID, exists := b.stylesCache[key]; exists {
		return sID
	}
	sID := b.createStyle(bold, align, top, bottom, left, right)
	b.stylesCache[key] = sID
	return sID
}

func (b *ExcelBuilder) cellAlignment(row int, isDesc bool) *excelize.Alignment {
	if isDesc && row >= b.dataStartRow {
		return &excelize.Alignment{Horizontal: "right", Vertical: "top", WrapText: true}
	}
	return &excelize.Alignment{Horizontal: "center", Vertical: "center"}
}

func (b *ExcelBuilder) cellBorders(row, col int) (top, bottom, left, right int) {
	top, bottom, left, right = borderThin, borderThin, borderThin, borderThin
	switch row {
	case 1:
		top, bottom = borderThick, borderThick
	case 2:
		top = borderThick
	case 7:
		top, bottom = borderThick, borderThick
	case b.dataStartRow:
		top = borderThick
	case b.maxR:
		bottom = borderThick
	}
	switch col {
	case 1:
		left = borderThick
	case 3:
		right = borderThick
	case firstQuestionCol:
		left = borderThick
	case b.maxC:
		right = borderThick
	}
	return
}

func (b *ExcelBuilder) createStyle(bold bool, align *excelize.Alignment, top, bottom, left, right int) int {
	border := []excelize.Border{
		{Type: "top", Color: borderColor, Style: top},
		{Type: "bottom", Color: borderColor, Style: bottom},
		{Type: "left", Color: borderColor, Style: left},
		{Type: "right", Color: borderColor, Style: right},
	}
	fnt := &excelize.Font{Family: defaultFont, Size: fontSize}
	if bold {
		fnt.Bold = true
	}
	sID, _ := b.xf.NewStyle(&excelize.Style{
		Font:      fnt,
		Alignment: align,
		Border:    border,
	})
	return sID
}

func (b *ExcelBuilder) configurePanes() {
	b.xf.SetPanes(b.sheet, &excelize.Panes{
		Freeze:      true,
		Split:       false,
		XSplit:      3,
		YSplit:      1,
		TopLeftCell: "D2",
		ActivePane:  "bottomRight",
	})
	b.xf.SetSheetView(b.sheet, 0, &excelize.ViewOptions{RightToLeft: func(b bool) *bool { return &b }(false)})
}

func (b *ExcelBuilder) flagSqref() string {
	return fmt.Sprintf("A%d:C%d", b.dataStartRow, b.maxR)
}

func (b *ExcelBuilder) flagFormula() string {
	return fmt.Sprintf(`$%s%d="%s"`, b.flagColName, b.dataStartRow, checkOn)
}
