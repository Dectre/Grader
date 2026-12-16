package manager

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
	"grader/internal/models"
	"grader/internal/utils"
)

const (
	outputDir = "output"
	pdfDir    = "PDFs"
	dataDir   = "Data"
	dirPerm   = 0755

	bom       = "\xef\xbb\xbf"
	missingID = "nan"

	studentsTemplate = bom + "نام,نام خانوادگی,نام کاربری\n"
	rubricTemplate   = bom + "Question,Max Grade\nسوال ۱,20\nسوال ۲,30\nسوال ۳,50\n"
)

type DataManager struct {
	documentLinks  map[string]DocumentChoice
	sqliteVersions map[string]int64
	AssignmentDir  string
	Students       []*models.Student
	studentIndex   map[string]int
	Questions      []string
	MaxGrades      []float64
	OutputDir      string
	ExcelPath      string
	CSVPath        string
	PDFDir         string
	DataDir        string
}

func newManager(assignmentDir string) *DataManager {
	dm := &DataManager{
		AssignmentDir: assignmentDir,
		DataDir:       filepath.Join(assignmentDir, "Data"),
		PDFDir:        filepath.Join(assignmentDir, "PDFs"),
		OutputDir:     filepath.Join(assignmentDir, "output"),
	}
	dm.ExcelPath = filepath.Join(dm.OutputDir, "grades.xlsx")
	dm.CSVPath = filepath.Join(dm.OutputDir, "grades.csv")
	return dm
}

func NewDataManager(assignmentDir string) (*DataManager, bool) {
	dm := newManager(assignmentDir)
	active, err := dm.sqliteActive()
	if err != nil {
		return nil, false
	}
	if active {
		if err := dm.loadSQLite(dm.sqlitePath()); err != nil {
			return nil, false
		}
		return dm, false
	}
	for _, dir := range []string{dm.OutputDir, dm.DataDir, dm.PDFDir} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return nil, false
		}
	}
	missing := false
	for name, template := range map[string]string{"rubric.csv": rubricTemplate, "students.csv": studentsTemplate} {
		path := filepath.Join(dm.DataDir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, []byte(template), 0600); err != nil {
				return nil, false
			}
			missing = true
		}
	}
	if missing {
		return nil, true
	}
	if err = dm.loadLegacy(); err != nil {
		return nil, false
	}
	return dm, false
}

func (dm *DataManager) loadLegacy() error {
	rubric, err := readInput(dm.DataDir, "rubric")
	if err != nil {
		return err
	}
	for _, row := range rubric {
		limit, _ := strconv.ParseFloat(row[1], 64)
		dm.Questions = append(dm.Questions, row[0])
		dm.MaxGrades = append(dm.MaxGrades, limit)
	}
	students, err := readInput(dm.DataDir, "students")
	if err != nil {
		return err
	}
	dm.studentIndex = make(map[string]int, len(students))
	for i, row := range students {
		student := dm.parseStudentRow(row, i)
		dm.Students = append(dm.Students, student)
		dm.studentIndex[student.ID] = i
	}
	if err := dm.loadDocumentLinks(); err != nil {
		return err
	}
	if err := dm.matchDocuments(); err != nil {
		return err
	}
	if err := dm.loadSavedData(); err != nil {
		return err
	}
	dm.recalcFullyGraded()
	return nil
}

func (dm *DataManager) parseHeaders(row []string) map[string]int {
	headers := make(map[string]int)
	for i, h := range row {
		headers[utils.RemoveBOM(strings.TrimSpace(h))] = i
	}
	return headers
}

func (dm *DataManager) parseStudentRow(row []string, idx int) *models.Student {
	name, surname, id := row[0], row[1], utils.CleanID(row[2])
	s := &models.Student{
		Index:        idx,
		ID:           id,
		Name:         name,
		Surname:      surname,
		Grades:       make(map[string]interface{}),
		IsSubmitted:  false,
		NotSubmitted: false,
	}
	for _, q := range dm.Questions {
		s.Grades[q] = ""
	}
	return s
}

func (dm *DataManager) loadSavedData() error {
	var records [][]string
	f, err := os.Open(dm.CSVPath)
	switch {
	case err == nil:
		defer f.Close()
		records, err = csv.NewReader(f).ReadAll()
		if err != nil {
			return err
		}
		if len(records) != len(dm.Students)+1 {
			return errors.New("incomplete grade snapshot")
		}
		return dm.restoreRows(records[0], records[1:])
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if _, err := os.Stat(dm.CSVPath + ".bak"); !os.IsNotExist(err) {
		return errors.New("restore missing snapshot")
	}
	if _, err := os.Stat(dm.ExcelPath); os.IsNotExist(err) {
		return nil
	}
	return dm.recoverWorkbook()
}

func (dm *DataManager) recoverWorkbook() error {
	xf, err := excelize.OpenFile(dm.ExcelPath)
	if err != nil {
		return err
	}
	defer xf.Close()
	rows, err := xf.GetRows(xf.GetSheetName(0), excelize.Options{RawCellValue: true})
	if err != nil {
		return err
	}
	// The legacy exporter places question names in row 1 and identity
	// headings in row 7. Only rows after these headers are submissions.
	if len(rows) != dataStartRow-1+len(dm.Students) || len(rows[6]) < 3 || rows[6][2] != "Student ID" {
		return errors.New("unrecognized workbook layout")
	}
	header := rows[0]
	if len(header) < 3 {
		return errors.New("missing worksheet columns")
	}
	copy(header[:3], rows[6][:3])
	if err := dm.restoreRows(header, rows[dataStartRow-1:]); err != nil {
		return err
	}
	return dm.recoverQuestionSheets(xf)
}

func (dm *DataManager) restoreRows(header []string, rows [][]string) error {
	headers := dm.parseHeaders(header)
	if len(header) != len(headers) {
		return errors.New("duplicate grade columns")
	}
	for _, key := range append([]string{"Student ID", "Not Submitted", "Description", "Flagged"}, dm.Questions...) {
		if _, ok := headers[key]; !ok {
			return errors.New("missing grade column: " + key)
		}
	}
	seen := make(map[string]bool)
	for _, row := range rows {
		if len(row) > len(header) {
			return errors.New("unexpected grade columns")
		}
		for len(row) < len(header) {
			row = append(row, "")
		}
		id := utils.CleanID(row[headers["Student ID"]])
		student := dm.StudentByID(id)
		if student == nil || seen[id] {
			return errors.New("roster mismatch")
		}
		seen[id] = true
		if err := dm.applySavedRow(student, row, headers); err != nil {
			return err
		}
	}
	return nil
}

func readCheck(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", checkOn:
		return true, nil
	case "false", checkOff, "":
		return false, nil
	}
	return false, errors.New("invalid checkbox value")
}

func (dm *DataManager) applySavedRow(s *models.Student, row []string, headers map[string]int) error {
	var err error
	s.Flagged, err = readCheck(row[headers["Flagged"]])
	if err != nil {
		return err
	}
	s.NotSubmitted, err = readCheck(row[headers["Not Submitted"]])
	if err != nil {
		return err
	}
	s.Description = row[headers["Description"]]
	if col, ok := headers[dm.questionNotesColumn()]; ok && row[col] != "" {
		if err := json.Unmarshal([]byte(row[col]), &s.QuestionNotes); err != nil {
			return fmt.Errorf("invalid question notes for student %s: %w", s.ID, err)
		}
		if err := ValidateQuestionNotes(s, s.QuestionNotes); err != nil {
			return err
		}
		if len(s.QuestionNotes) == 0 {
			s.QuestionNotes = nil
		}
	}
	s.IsSubmitted = s.NotSubmitted
	for i, q := range dm.Questions {
		raw := strings.TrimSpace(row[headers[q]])
		if raw == "" {
			continue
		}
		grade, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(grade) || math.IsInf(grade, 0) || grade < 0 || grade > dm.MaxGrades[i] || s.NotSubmitted {
			return errors.New("invalid saved grade for " + q)
		}
		s.Grades[q] = grade
		s.IsSubmitted = true
		s.TotalScore += grade
	}
	if col, ok := headers["_Submitted"]; ok {
		submitted, err := readCheck(row[col])
		if err != nil || (!submitted && s.IsSubmitted) {
			return errors.New("inconsistent submission state")
		}
		s.IsSubmitted = submitted
	} else if !s.IsSubmitted && s.Description != "" {
		return errors.New("comment without submission status requires review")
	}
	return nil
}

// StudentByID returns the current row. Writes may replace the row pointer
// without changing its roster position or updating the index.
func (dm *DataManager) StudentByID(id string) *models.Student {
	index, ok := dm.studentIndex[id]
	if !ok {
		return nil
	}
	return dm.Students[index]
}

func (dm *DataManager) recalcFullyGraded() {
	for _, student := range dm.Students {
		dm.recalcStudent(student)
	}
}

func (dm *DataManager) recalcStudent(student *models.Student) {
	student.FullyGraded = false
	if student.NotSubmitted || len(dm.Questions) == 0 {
		return
	}
	for _, question := range dm.Questions {
		if _, ok := student.Grades[question].(float64); !ok {
			return
		}
	}
	student.FullyGraded = true
}

// The API serializes access. Publish the changed row only after CSV commit.
func (dm *DataManager) change(id, action string, actor AuditActor, apply func(*models.Student)) error {
	student := dm.StudentByID(id)
	if student == nil {
		return os.ErrNotExist
	}
	next := *student
	next.Grades = maps.Clone(student.Grades)
	apply(&next)
	dm.recalcStudent(&next)
	return dm.commitGradeChange(student, &next, action, 0, actor)
}

func (dm *DataManager) commitGradeChange(student, next *models.Student, action string, source int64, actor AuditActor) error {
	dm.Students[student.Index] = next
	var err error
	if dm.sqliteVersions != nil {
		err = dm.saveSQLiteStudent(student, next, action, source, actor)
	} else {
		err = dm.writeCSVReport()
	}
	if err != nil {
		dm.Students[student.Index] = student
		return err
	}
	return nil
}

func (dm *DataManager) SaveGrade(id string, grades map[string]interface{}, comments *string, notSub *bool) error {
	return dm.SaveGradeAs(id, grades, comments, notSub, AuditActor{Reason: "Submitted grades"})
}

func (dm *DataManager) SaveGradeAs(id string, grades map[string]any, comments *string, notSub *bool, actor AuditActor) error {
	return dm.SaveGradeWithNotes(id, grades, comments, nil, notSub, actor)
}

func (dm *DataManager) SaveGradeWithNotes(id string, grades map[string]any, comments *string, notes map[string]string, notSub *bool, actor AuditActor) error {
	if student := dm.StudentByID(id); student != nil {
		if err := ValidateQuestionNotes(student, notes); err != nil {
			return err
		}
	}
	return dm.change(id, "grade", actor, func(s *models.Student) {
		for q, v := range grades {
			s.Grades[q] = v
		}
		if comments != nil {
			s.Description = *comments
		}
		if len(notes) > 0 {
			next := make(map[string]string, len(s.QuestionNotes))
			maps.Copy(next, s.QuestionNotes)
			for q, note := range notes {
				if note == "" {
					delete(next, q)
				} else {
					next[q] = note
				}
			}
			s.QuestionNotes = next
			if len(next) == 0 {
				s.QuestionNotes = nil
			}
		}
		if notSub != nil {
			s.NotSubmitted = *notSub
		}
		s.TotalScore = 0
		for _, q := range dm.Questions {
			if s.NotSubmitted {
				s.Grades[q] = ""
				continue
			}
			if grade, ok := s.Grades[q].(float64); ok {
				s.TotalScore += grade
			}
		}
		s.IsSubmitted = true
	})
}

func (dm *DataManager) SetFlag(id string, flagged bool) error {
	return dm.SetFlagAs(id, flagged, AuditActor{Reason: "Changed review flag"})
}

func (dm *DataManager) SetFlagAs(id string, flagged bool, actor AuditActor) error {
	return dm.change(id, "flag", actor, func(s *models.Student) { s.Flagged = flagged })
}

func (dm *DataManager) GetStats() map[string]interface{} {
	stats := make(map[string]interface{})
	for _, q := range append(dm.Questions, "Total Score") {
		stats[q] = dm.calculateQuestionStats(q)
	}
	return map[string]interface{}{
		"total_students": len(dm.Students),
		"data":           stats,
	}
}

func (dm *DataManager) calculateQuestionStats(question string) map[string]float64 {
	vals, count := dm.collectQuestionValues(question)
	if len(vals) == 0 {
		return map[string]float64{
			"avg":   0,
			"med":   0,
			"max":   0,
			"min":   0,
			"count": count,
		}
	}
	sort.Float64s(vals)
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	avg := math.Round((sum/float64(len(vals)))*100) / 100
	maxVal := math.Round(vals[len(vals)-1]*100) / 100
	minVal := math.Round(vals[0]*100) / 100
	med := dm.calculateMedian(vals)
	return map[string]float64{
		"avg":   avg,
		"med":   med,
		"max":   maxVal,
		"min":   minVal,
		"count": count,
	}
}

func (dm *DataManager) collectQuestionValues(question string) ([]float64, float64) {
	var vals []float64
	count := 0.0
	for _, s := range dm.Students {
		if s.IsSubmitted && !s.NotSubmitted {
			if question == "Total Score" {
				if s.FullyGraded {
					vals = append(vals, s.TotalScore)
				}
			} else if val, ok := s.Grades[question].(float64); ok {
				vals = append(vals, val)
			}
		}
		if !s.NotSubmitted {
			if question == "Total Score" {
				if s.FullyGraded {
					count++
				}
			} else if _, ok := s.Grades[question].(float64); ok {
				count++
			}
		}
	}
	return vals, count
}

func (dm *DataManager) calculateMedian(vals []float64) float64 {
	mid := len(vals) / 2
	var med float64
	if len(vals)%2 == 0 {
		med = (vals[mid-1] + vals[mid]) / 2
	} else {
		med = vals[mid]
	}
	return math.Round(med*100) / 100
}
