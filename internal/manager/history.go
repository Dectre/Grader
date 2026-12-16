package manager

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"grader/internal/models"
)

var (
	ErrHistoryUnavailable = errors.New("grade history is available after SQLite migration")
	ErrHistoryEmpty       = errors.New("no compatible changes remain in this direction")
)

const schemaV2 = `
CREATE TABLE grade_event (
 id INTEGER PRIMARY KEY,
 student_id TEXT NOT NULL REFERENCES student(id),
 record_version INTEGER NOT NULL,
 action TEXT NOT NULL CHECK (action IN ('grade','flag','undo','redo')),
 source_event INTEGER REFERENCES grade_event(id),
 actor TEXT NOT NULL,
 reason TEXT NOT NULL,
 recorded_at TEXT NOT NULL,
 before_json TEXT NOT NULL,
 after_json TEXT NOT NULL,
 UNIQUE(student_id,record_version)
) STRICT;
PRAGMA user_version=2;
`

type AuditActor struct {
	Name   string
	Reason string
}

type GradeSnapshot struct {
	Grades        map[string]any    `json:"grades"`
	QuestionNotes map[string]string `json:"question_notes,omitempty"`
	Description   string            `json:"description"`
	Submitted     bool              `json:"submitted"`
	Absent        bool              `json:"absent"`
	Flagged       bool              `json:"flagged"`
}

type GradeEvent struct {
	ID      int64         `json:"id"`
	Version int64         `json:"version"`
	Action  string        `json:"action"`
	Source  int64         `json:"source,omitempty"`
	Actor   string        `json:"actor"`
	Reason  string        `json:"reason"`
	At      string        `json:"recorded_at"`
	Before  GradeSnapshot `json:"before"`
	After   GradeSnapshot `json:"after"`
}

type GradeHistory struct {
	Events []GradeEvent `json:"events"`
	Undo   bool         `json:"undo"`
	Redo   bool         `json:"redo"`
}

func gradeSnapshot(s *models.Student) GradeSnapshot {
	return GradeSnapshot{Grades: s.Grades, Description: s.Description, QuestionNotes: s.QuestionNotes, Submitted: s.IsSubmitted, Absent: s.NotSubmitted, Flagged: s.Flagged}
}

func (dm *DataManager) HasGradeHistory() bool { return dm.sqliteVersions != nil }

func upgradeHistory(tx *sql.Tx) error {
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 1 {
		if _, err := tx.Exec(schemaV2); err != nil {
			return err
		}
		version = 2
	}
	if version == 2 {
		_, err := tx.Exec(schemaV3)
		return err
	}
	if version != sqliteSchemaVersion {
		return fmt.Errorf("unsupported SQLite schema %d", version)
	}
	return nil
}

func (dm *DataManager) recordEvent(tx *sql.Tx, id string, kind string, source int64, actor AuditActor, before, after GradeSnapshot) error {
	left, err := json.Marshal(before)
	if err != nil {
		return err
	}
	right, err := json.Marshal(after)
	if err != nil {
		return err
	}
	var reference any
	if source != 0 {
		reference = source
	}
	if actor.Name == "" {
		actor.Name = "Local host"
	}
	_, err = tx.Exec(`INSERT INTO grade_event
 (student_id,record_version,action,source_event,actor,reason,recorded_at,before_json,after_json)
 VALUES (?,?,?,?,?,?,?,?,?)`, id, dm.sqliteVersions[id]+1, kind, reference, actor.Name, actor.Reason,
		time.Now().UTC().Format(time.RFC3339Nano), string(left), string(right))
	return err
}

type historyStacks struct {
	undo, redo []GradeEvent
	tail       []GradeEvent
}

func (dm *DataManager) historyStacks(id string) (historyStacks, error) {
	stacks := historyStacks{tail: []GradeEvent{}}
	if !dm.HasGradeHistory() {
		return stacks, ErrHistoryUnavailable
	}
	db, err := openSQLite(dm.sqlitePath(), "ro")
	if err != nil {
		return stacks, err
	}
	defer db.Close()
	if err = verifySchema(db, filepath.Base(dm.AssignmentDir)); err != nil {
		return stacks, err
	}
	var schema int
	if err = db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return stacks, err
	}
	if schema == 1 {
		return stacks, nil
	}
	rows, err := db.Query(`SELECT id,record_version,action,source_event,actor,reason,recorded_at,before_json,after_json
 FROM grade_event WHERE student_id=? ORDER BY record_version`, id)
	if err != nil {
		return stacks, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		var ev GradeEvent
		var source sql.NullInt64
		var before, after []byte
		if err := rows.Scan(&ev.ID, &ev.Version, &ev.Action, &source, &ev.Actor, &ev.Reason, &ev.At, &before, &after); err != nil {
			return stacks, err
		}
		ev.Source = source.Int64
		if err := json.Unmarshal(before, &ev.Before); err != nil {
			return stacks, err
		}
		if err := json.Unmarshal(after, &ev.After); err != nil {
			return stacks, err
		}
		if ev.Version != last+1 {
			// Document changes increment the same record version. Crossing that
			// boundary could restore marks for a different file.
			stacks.undo = nil
			stacks.redo = nil
		}
		switch ev.Action {
		case "grade", "flag":
			stacks.undo = append(stacks.undo, ev)
			stacks.redo = nil
		case "undo":
			if tail := len(stacks.undo) - 1; tail >= 0 && stacks.undo[tail].ID == ev.Source {
				stacks.redo = append(stacks.redo, stacks.undo[tail])
				stacks.undo = stacks.undo[:tail]
			}
		case "redo":
			if tail := len(stacks.redo) - 1; tail >= 0 && stacks.redo[tail].ID == ev.Source {
				stacks.undo = append(stacks.undo, stacks.redo[tail])
				stacks.redo = stacks.redo[:tail]
			}
		}
		if len(stacks.tail) == 30 {
			copy(stacks.tail, stacks.tail[1:])
			stacks.tail = stacks.tail[:29]
		}
		stacks.tail = append(stacks.tail, ev)
		last = ev.Version
	}
	if last != dm.sqliteVersions[id] {
		stacks.undo = nil
		stacks.redo = nil
	}
	return stacks, rows.Err()
}

func (dm *DataManager) GradeHistory(id string) (GradeHistory, error) {
	if dm.StudentByID(id) == nil {
		return GradeHistory{}, os.ErrNotExist
	}
	stacks, err := dm.historyStacks(id)
	return GradeHistory{Events: stacks.tail, Undo: len(stacks.undo) > 0, Redo: len(stacks.redo) > 0}, err
}

func (dm *DataManager) ReplayGradeChange(id, direction string, actor AuditActor) error {
	if direction != "undo" && direction != "redo" {
		return errors.New("unknown history direction")
	}
	current := dm.StudentByID(id)
	if current == nil {
		return os.ErrNotExist
	}
	stacks, err := dm.historyStacks(id)
	if err != nil {
		return err
	}
	stack := stacks.undo
	if direction == "redo" {
		stack = stacks.redo
	}
	if len(stack) == 0 {
		return ErrHistoryEmpty
	}
	event := stack[len(stack)-1]
	from, to := event.After, event.Before
	if direction == "redo" {
		from, to = event.Before, event.After
	}
	if !reflect.DeepEqual(gradeSnapshot(current), from) {
		return ErrRecordConflict
	}
	next := *current
	if err := dm.restoreGradeSnapshot(&next, to); err != nil {
		return err
	}
	return dm.commitGradeChange(current, &next, direction, event.ID, actor)
}

func (dm *DataManager) restoreGradeSnapshot(s *models.Student, snapshot GradeSnapshot) error {
	if len(snapshot.Grades) != len(dm.Questions) || snapshot.Absent && !snapshot.Submitted {
		return errors.New("invalid grade history snapshot")
	}
	s.Grades = maps.Clone(snapshot.Grades)
	s.TotalScore = 0
	for i, q := range dm.Questions {
		value, ok := s.Grades[q]
		if ok && value == "" {
			continue
		}
		score, numeric := value.(float64)
		if !numeric || !finite(score) || score < 0 || score > dm.MaxGrades[i] || snapshot.Absent || !snapshot.Submitted {
			return errors.New("grade history snapshot does not match the rubric")
		}
		s.TotalScore += score
	}
	if err := ValidateQuestionNotes(s, snapshot.QuestionNotes); err != nil {
		return err
	}
	s.QuestionNotes = maps.Clone(snapshot.QuestionNotes)
	s.Description = snapshot.Description
	s.IsSubmitted = snapshot.Submitted
	s.NotSubmitted = snapshot.Absent
	s.Flagged = snapshot.Flagged
	dm.recalcStudent(s)
	return nil
}
