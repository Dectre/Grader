package manager

import (
	"database/sql"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"grader/internal/models"
)

const questionNotesSheet = "Question Notes"
const maxQuestionNoteLength = 4000

func validateQuestionNote(student *models.Student, question, note string) error {
	if _, ok := student.Grades[question]; !ok {
		return fmt.Errorf("unknown question: %s", question)
	}
	if utf8.RuneCountInString(note) > maxQuestionNoteLength {
		return fmt.Errorf("keep the note for %s within %d characters", question, maxQuestionNoteLength)
	}
	return nil
}

func ValidateQuestionNotes(student *models.Student, notes map[string]string) error {
	for question, note := range notes {
		if err := validateQuestionNote(student, question, note); err != nil {
			return err
		}
	}
	return nil
}

func (dm *DataManager) questionNotesColumn() string {
	column := "_QuestionNotes"
	for slices.Contains(dm.Questions, column) {
		column += "_"
	}
	return column
}

func (dm *DataManager) restoreQuestionNote(id, question, note string) error {
	student := dm.StudentByID(id)
	if student == nil || note == "" || student.QuestionNotes[question] != "" {
		return fmt.Errorf("invalid or duplicate question note for student %s", id)
	}
	if err := validateQuestionNote(student, question, note); err != nil {
		return err
	}
	if student.QuestionNotes == nil {
		student.QuestionNotes = make(map[string]string)
	}
	student.QuestionNotes[question] = note
	return nil
}

func insertQuestionNotes(tx *sql.Tx, student *models.Student) error {
	for question, note := range student.QuestionNotes {
		if _, err := tx.Exec("INSERT INTO question_note (student_id,question,note) VALUES (?,?,?)", student.ID, question, note); err != nil {
			return err
		}
	}
	return nil
}

func (dm *DataManager) writeQuestionNotesSheet(xf *excelize.File) error {
	row := 0
	for _, student := range dm.Students {
		if len(student.QuestionNotes) == 0 {
			continue
		}
		for _, question := range dm.Questions {
			note := student.QuestionNotes[question]
			if note == "" {
				continue
			}
			if row == 0 {
				if _, err := xf.NewSheet(questionNotesSheet); err != nil {
					return err
				}
				columns := []string{"Student ID", "Question", "Note"}
				if err := xf.SetSheetRow(questionNotesSheet, "A1", &columns); err != nil {
					return err
				}
				if err := xf.SetColWidth(questionNotesSheet, "A", "A", 18); err != nil {
					return err
				}
				if err := xf.SetColWidth(questionNotesSheet, "B", "B", 30); err != nil {
					return err
				}
				if err := xf.SetColWidth(questionNotesSheet, "C", "C", 65); err != nil {
					return err
				}
				row = 1
			}
			row++
			cells := []string{student.ID, question, note}
			if err := xf.SetSheetRow(questionNotesSheet, fmt.Sprintf("A%d", row), &cells); err != nil {
				return err
			}
		}
	}
	return nil
}

func (dm *DataManager) recoverQuestionNotes(xf *excelize.File) error {
	index, err := xf.GetSheetIndex(questionNotesSheet)
	if err != nil || index < 0 {
		return err
	}
	rows, err := xf.GetRows(questionNotesSheet, excelize.Options{RawCellValue: true})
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
