package manager

import (
	"database/sql"
	"fmt"
	"slices"
	"unicode/utf8"

	"grader/internal/models"
)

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
