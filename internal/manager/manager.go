package manager

import (
	"encoding/csv"
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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
	AssignmentDir string
	Students      []*models.Student
	Questions     []string
	MaxGrades     []float64
	OutputDir     string
	ExcelPath     string
	CSVPath       string
	PDFDir        string
	DataDir       string
}

func NewDataManager(assignmentDir string) (*DataManager, bool) {
	dm := &DataManager{
		AssignmentDir: assignmentDir,
		DataDir:       filepath.Join(assignmentDir, "Data"),
		PDFDir:        filepath.Join(assignmentDir, "PDFs"),
		OutputDir:     filepath.Join(assignmentDir, "output"),
	}
	dm.ExcelPath = filepath.Join(dm.OutputDir, "grades.xlsx")
	dm.CSVPath = filepath.Join(dm.OutputDir, "grades.csv")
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
	rubric, err := readInput(dm.DataDir, "rubric")
	if err != nil {
		return nil, false
	}
	for _, row := range rubric {
		limit, _ := strconv.ParseFloat(row[1], 64)
		dm.Questions = append(dm.Questions, row[0])
		dm.MaxGrades = append(dm.MaxGrades, limit)
	}
	students, err := readInput(dm.DataDir, "students")
	if err != nil {
		return nil, false
	}
	for i, row := range students {
		dm.Students = append(dm.Students, dm.parseStudentRow(row, i))
	}
	if err := dm.loadSavedData(); err != nil {
		return nil, false
	}
	dm.recalcFullyGraded()
	return dm, false
}

func (dm *DataManager) findPDF(name, surname, id string) string {
	files, err := os.ReadDir(dm.PDFDir)
	if err != nil {
		return ""
	}
	firstName := utils.CleanString(name)
	lastName := utils.CleanString(surname)
	cleanID := utils.CleanString(id)
	var bestPath string
	var bestTime time.Time
	var idPath string
	for _, file := range files {
		if !strings.HasSuffix(strings.ToLower(file.Name()), ".pdf") {
			continue
		}
		cleanFile := utils.CleanString(file.Name())
		if match := dm.matchPDFByName(cleanFile, firstName, lastName); match {
			info, err := file.Info()
			if err == nil && (bestPath == "" || info.ModTime().After(bestTime)) {
				bestPath = filepath.Join(dm.PDFDir, file.Name())
				bestTime = info.ModTime()
			}
		}
		if idPath == "" && cleanID != "" && strings.Contains(cleanFile, cleanID) {
			idPath = filepath.Join(dm.PDFDir, file.Name())
		}
	}
	if bestPath != "" {
		return bestPath
	}
	return idPath
}

func (dm *DataManager) matchPDFByName(cleanFile, firstName, lastName string) bool {
	return firstName != "" && lastName != "" && strings.Contains(cleanFile, firstName) && strings.Contains(cleanFile, lastName)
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
	pdf := dm.findPDF(name, surname, id)
	s := &models.Student{
		Index:        idx,
		ID:           id,
		Name:         name,
		Surname:      surname,
		HasPDF:       pdf != "",
		PDFPath:      pdf,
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
		headers := dm.parseHeaders(records[0])
		if _, ok := headers["Student ID"]; !ok {
			return errors.New("missing identifier")
		}
		for _, q := range dm.Questions {
			if _, ok := headers[q]; !ok {
				return errors.New("rubric mismatch")
			}
		}
		seen := make(map[string]bool)
		for _, row := range records[1:] {
			id := utils.CleanID(row[headers["Student ID"]])
			if seen[id] || dm.findStudent(id) == nil {
				return errors.New("roster mismatch")
			}
			seen[id] = true
			dm.applySavedRow(row, headers)
		}
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if _, err := os.Stat(dm.CSVPath + ".bak"); !os.IsNotExist(err) {
		return errors.New("restore missing snapshot")
	}
	if _, err := os.Stat(dm.ExcelPath); os.IsNotExist(err) {
		return nil
	}
	records = dm.loadFromExcel()
	if len(records) < 2 {
		return errors.New("invalid workbook")
	}
	headers := dm.parseHeaders(records[0])
	headers["Student ID"] = 2
	for _, row := range records[1:] {
		if len(row) < 3 {
			return errors.New("missing student ID")
		}
		for len(row) < len(records[0]) {
			row = append(row, "")
		}
		dm.applySavedRow(row, headers)
	}
	return nil
}

func (dm *DataManager) loadFromExcel() [][]string {
	if _, err := os.Stat(dm.ExcelPath); err != nil {
		return nil
	}
	xf, err := excelize.OpenFile(dm.ExcelPath)
	if err != nil {
		return nil
	}
	defer xf.Close()
	sheet := xf.GetSheetName(0)
	records, _ := xf.GetRows(sheet)
	var filtered [][]string
	for _, row := range records {
		if len(row) == 0 {
			continue
		}
		firstCol := strings.TrimSpace(row[0])
		if dm.isStatRow(firstCol) {
			continue
		}
		filtered = append(filtered, row)
	}
	return filtered
}

func (dm *DataManager) isStatRow(firstCol string) bool {
	stats := []string{"Mean", "Median", "Max", "Min", "First Name", "Graded Count"}
	for _, s := range stats {
		if firstCol == s {
			return true
		}
	}
	return false
}

func (dm *DataManager) applySavedRow(row []string, headers map[string]int) {
	idIdx, hasID := headers["Student ID"]
	if !hasID {
		return
	}
	id := utils.CleanID(row[idIdx])
	if id == "" || id == missingID {
		return
	}
	s := dm.findStudent(id)
	if s == nil {
		return
	}
	if val, ok := headers["_Submitted"]; ok {
		s.IsSubmitted = strings.EqualFold(strings.TrimSpace(row[val]), "true")
	}
	if val, ok := headers["Not Submitted"]; ok {
		v := strings.TrimSpace(row[val])
		s.NotSubmitted = strings.EqualFold(v, "true") || v == "☑"
	}
	if val, ok := headers["Flagged"]; ok {
		v := strings.TrimSpace(row[val])
		s.Flagged = strings.EqualFold(v, "true") || v == "☑"
	}
	if val, ok := headers["Description"]; ok {
		s.Description = strings.TrimSpace(row[val])
	}
	if val, ok := headers["Total Score"]; ok {
		if t, err := strconv.ParseFloat(strings.TrimSpace(row[val]), 64); err == nil {
			s.TotalScore = t
		}
	}
	for _, q := range dm.Questions {
		if val, ok := headers[q]; ok {
			cleanVal := strings.TrimSpace(row[val])
			if cleanVal != "" {
				if g, err := strconv.ParseFloat(cleanVal, 64); err == nil {
					s.Grades[q] = g
				}
			}
		}
	}
}

func (dm *DataManager) findStudent(id string) *models.Student {
	for _, s := range dm.Students {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (dm *DataManager) recalcFullyGraded() {
	for _, s := range dm.Students {
		if s.NotSubmitted || len(dm.Questions) == 0 {
			s.FullyGraded = false
			continue
		}
		full := true
		for _, q := range dm.Questions {
			if _, ok := s.Grades[q].(float64); !ok {
				full = false
				break
			}
		}
		s.FullyGraded = full
	}
}

// The API serializes access. Publish the changed row only after CSV commit.
func (dm *DataManager) change(id string, apply func(*models.Student)) error {
	student := dm.findStudent(id)
	if student == nil {
		return os.ErrNotExist
	}
	next := *student
	next.Grades = maps.Clone(student.Grades)
	apply(&next)
	dm.Students[student.Index] = &next
	dm.recalcFullyGraded()
	if err := dm.writeCSVReport(); err != nil {
		dm.Students[student.Index] = student
		return err
	}
	return nil
}

func (dm *DataManager) SaveGrade(id string, grades map[string]interface{}, comments *string, notSub *bool) error {
	return dm.change(id, func(s *models.Student) {
		for q, v := range grades {
			s.Grades[q] = v
		}
		if comments != nil {
			s.Description = *comments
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
	return dm.change(id, func(s *models.Student) { s.Flagged = flagged })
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
