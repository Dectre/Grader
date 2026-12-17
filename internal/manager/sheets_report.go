package manager

// SheetsRows is independent of the workbook and contains committed grades only.
func (dm *DataManager) SheetsRows() [][]any {
	header := []any{"First Name", "Last Name", "Student ID"}
	for _, question := range dm.Questions {
		header = append(header, "Grade "+question)
	}
	header = append(header, "Total Score", "Description", "Not Submitted", "Fully Graded", "Flagged")
	for _, question := range dm.Questions {
		header = append(header, "Note "+question)
	}
	rows := make([][]any, 1, len(dm.Students)+1)
	rows[0] = header
	for _, student := range dm.Students {
		values := make([]any, 0, len(header))
		values = append(values, student.Name, student.Surname, student.ID)
		for _, question := range dm.Questions {
			values = append(values, excelGrade(student, question))
		}
		var total any
		if student.NotSubmitted || student.FullyGraded {
			total = student.TotalScore
		}
		values = append(values, total, student.Description, student.NotSubmitted, student.FullyGraded, student.Flagged)
		for _, question := range dm.Questions {
			values = append(values, student.QuestionNotes[question])
		}
		rows = append(rows, values)
	}
	return rows
}
