package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/gin-gonic/gin"
	"grader/internal/manager"
	"grader/internal/models"
)

type documentSnapshot struct {
	PDF            string
	Size, Modified int64
	Link           manager.DocumentChoice
}

func (s *gradingSession) documentSnapshot(student *models.Student) documentSnapshot {
	snapshot := documentSnapshot{PDF: filepath.Base(student.PDFPath)}
	if info, err := os.Stat(student.PDFPath); err == nil {
		snapshot.Size, snapshot.Modified = info.Size(), info.ModTime().UnixNano()
	}
	snapshot.Link, _ = s.dm.DocumentChoice(student.ID)
	return snapshot
}

func snapshotDigest(snapshot any) string {
	encoded, _ := json.Marshal(snapshot)
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

func (s *gradingSession) draftBase(student *models.Student) string {
	document := s.documentSnapshot(student)
	snapshot := struct {
		Questions         []string
		MaxGrades         []float64
		Grades            map[string]any
		Comments, PDF     string
		Absent, Submitted bool
		Size, Modified    int64
		Link              manager.DocumentChoice
		QuestionNotes     map[string]string `json:",omitempty"`
	}{
		Questions: s.dm.Questions, MaxGrades: s.dm.MaxGrades, Grades: student.Grades,
		Comments: student.Description, PDF: document.PDF,
		Absent: student.NotSubmitted, Submitted: student.IsSubmitted, Size: document.Size,
		Modified: document.Modified, Link: document.Link, QuestionNotes: student.QuestionNotes,
	}
	return snapshotDigest(snapshot)
}

func (s *gradingSession) readDraft(student *models.Student) (*manager.Draft, error) {
	draft, err := s.dm.ReadDraft(student.ID)
	if err != nil || draft == nil {
		return draft, err
	}
	// A crash between grade submission and draft cleanup can leave an exact copy.
	if student.IsSubmitted && draft.Comments == student.Description && draft.NotSubmitted == student.NotSubmitted &&
		reflect.DeepEqual(draft.Grades, student.Grades) {
		for question, note := range draft.QuestionNotes {
			if student.QuestionNotes[question] != note {
				return draft, nil
			}
		}
		return nil, s.dm.SaveDraft(student.ID, draft.ID, nil)
	}
	return draft, nil
}

func (s *gradingSession) handleDraft(c *gin.Context) {
	student := s.findStudent(c.Param("id"))
	if student == nil {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	var input struct {
		Expected      string            `json:"expected"`
		Base          string            `json:"base"`
		Grades        map[string]any    `json:"grades"`
		QuestionNotes map[string]string `json:"question_notes"`
		Comments      string            `json:"comments"`
		NotSubmitted  bool              `json:"not_submitted"`
		Discard       bool              `json:"discard"`
	}
	if !decodeChange(c, &input) {
		return
	}
	var next *manager.Draft
	if !input.Discard {
		if input.Base != s.draftBase(student) {
			c.JSON(409, gin.H{"error": "Saved grades or the PDF changed. Reopen this student to compare."})
			return
		}
		if input.Grades == nil {
			c.JSON(422, gin.H{"error": "Expected draft grades"})
			return
		}
		if len(input.Grades) != len(s.dm.Questions) {
			c.JSON(422, gin.H{"error": "Draft rubric changed"})
			return
		}
		for _, q := range s.dm.Questions {
			value, ok := input.Grades[q]
			if _, number := value.(float64); ok && (number || value == "") {
				continue
			}
			c.JSON(422, gin.H{"error": "Invalid draft value for " + q})
			return
		}
		if err := manager.ValidateQuestionNotes(student, input.QuestionNotes); err != nil {
			c.JSON(422, gin.H{"error": err.Error()})
			return
		}
		next = &manager.Draft{
			ID: rand.Text(), Base: input.Base, SavedAt: time.Now().UTC(), Grades: input.Grades,
			Comments: input.Comments, QuestionNotes: input.QuestionNotes, NotSubmitted: input.NotSubmitted,
		}
	}
	if err := s.dm.SaveDraft(student.ID, input.Expected, next); err != nil {
		if errors.Is(err, manager.ErrDraftConflict) {
			c.JSON(409, gin.H{"error": err.Error()})
			return
		}
		c.JSON(500, gin.H{"error": "Could not store the draft. Keep this tab open and check the output folder."})
		return
	}
	c.JSON(200, gin.H{"draft": next})
}
