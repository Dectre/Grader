package manager

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"grader/internal/models"
	_ "modernc.org/sqlite"
)

const sqliteSchemaVersion = 3

const schemaV3 = `
CREATE TABLE question_note (
 student_id TEXT NOT NULL REFERENCES student(id),
 question TEXT NOT NULL REFERENCES rubric(name),
 note TEXT NOT NULL CHECK (note <> ''),
 PRIMARY KEY (student_id, question)
) STRICT;
PRAGMA user_version=3;
`

const schemaV1 = `
CREATE TABLE assignment (folder TEXT PRIMARY KEY) STRICT;
CREATE TABLE rubric (
 name TEXT PRIMARY KEY,
 position INTEGER UNIQUE NOT NULL CHECK (position >= 0),
 maximum REAL NOT NULL CHECK (maximum > 0)
) STRICT;
CREATE TABLE student (
 id TEXT PRIMARY KEY,
 position INTEGER UNIQUE NOT NULL CHECK (position >= 0),
 given_name TEXT NOT NULL,
 family_name TEXT NOT NULL,
 submitted INTEGER NOT NULL CHECK (submitted IN (0, 1)),
 absent INTEGER NOT NULL CHECK (absent IN (0, 1) AND absent <= submitted),
 flagged INTEGER NOT NULL CHECK (flagged IN (0, 1)),
 description TEXT NOT NULL,
 version INTEGER NOT NULL CHECK (version >= 1)
) STRICT;
CREATE TABLE mark (
 student_id TEXT NOT NULL REFERENCES student(id),
 question TEXT NOT NULL REFERENCES rubric(name),
 score REAL NOT NULL CHECK (score >= 0),
 PRIMARY KEY (student_id, question)
) STRICT;
CREATE TABLE document_link (
 student_id TEXT PRIMARY KEY REFERENCES student(id),
 name TEXT NOT NULL COLLATE NOCASE,
 version TEXT NOT NULL CHECK (
    (name = '' AND version = '') OR (name <> '' AND length(version) = 64)
 )
) STRICT;
CREATE UNIQUE INDEX assigned_document ON document_link(name) WHERE name <> '';
PRAGMA user_version=1;
`

var ErrRecordConflict = errors.New("record changed since this assignment was opened")

func (dm *DataManager) sqliteDir() string {
	return filepath.Join(dm.OutputDir, "sqlite")
}

func (dm *DataManager) sqlitePath() string {
	return filepath.Join(dm.sqliteDir(), "grades.sqlite")
}

func (dm *DataManager) sqliteActive() (bool, error) {
	if err := rejectLink(dm.sqliteDir()); err != nil {
		return false, err
	}
	info, err := os.Stat(dm.sqliteDir())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, errors.New("invalid sqlite storage directory")
	}
	return true, nil
}

func openSQLite(path, mode string) (*sql.DB, error) {
	if err := rejectLink(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	normalized := filepath.ToSlash(abs)
	if !strings.HasPrefix(normalized, "/") {
		normalized = "/" + normalized
	}
	location := url.URL{Scheme: "file", Path: normalized}
	params := url.Values{"mode": {mode}, "_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "synchronous(FULL)"}}
	location.RawQuery = params.Encode()
	db, err := sql.Open("sqlite", location.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func verifySchema(db *sql.DB, folder string) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 1 || version > sqliteSchemaVersion {
		return fmt.Errorf("unsupported SQLite schema %d", version)
	}
	var actual string
	if err := db.QueryRow("SELECT folder FROM assignment").Scan(&actual); err != nil {
		return err
	}
	if actual != folder {
		return errors.New("SQLite file belongs to a different assignment folder")
	}
	return nil
}

func loadRows(db *sql.DB, query string, scan func(*sql.Rows) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (dm *DataManager) loadSQLite(path string) error {
	db, err := openSQLite(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if err = verifySchema(db, filepath.Base(dm.AssignmentDir)); err != nil {
		return err
	}
	limits := map[string]float64{}
	if err = loadRows(db, "SELECT name, position, maximum FROM rubric ORDER BY position", func(r *sql.Rows) error {
		var name string
		var position int
		var maximum float64
		if err := r.Scan(&name, &position, &maximum); err != nil {
			return err
		}
		if name == "" || position != len(dm.Questions) || !finite(maximum) || maximum <= 0 {
			return errors.New("invalid SQLite rubric")
		}
		dm.Questions = append(dm.Questions, name)
		dm.MaxGrades = append(dm.MaxGrades, maximum)
		limits[name] = maximum
		return nil
	}); err != nil {
		return err
	}
	if len(dm.Questions) == 0 {
		return errors.New("empty SQLite rubric")
	}
	dm.studentIndex = map[string]int{}
	dm.sqliteVersions = map[string]int64{}
	if err = loadRows(db, `SELECT id,position,given_name,family_name,submitted,absent,flagged,description,version FROM student ORDER BY position`, func(r *sql.Rows) error {
		var row models.Student
		var version int64
		if err := r.Scan(&row.ID, &row.Index, &row.Name, &row.Surname, &row.IsSubmitted, &row.NotSubmitted, &row.Flagged, &row.Description, &version); err != nil {
			return err
		}
		if row.ID == "" || row.Index != len(dm.Students) || version < 1 {
			return errors.New("invalid SQLite student")
		}
		row.Grades = make(map[string]any, len(dm.Questions))
		for _, q := range dm.Questions {
			row.Grades[q] = ""
		}
		dm.Students = append(dm.Students, &row)
		dm.studentIndex[row.ID] = row.Index
		dm.sqliteVersions[row.ID] = version
		return nil
	}); err != nil {
		return err
	}
	if len(dm.Students) == 0 {
		return errors.New("empty SQLite roster")
	}
	if err = loadRows(db, "SELECT student_id,question,score FROM mark", func(r *sql.Rows) error {
		var id, question string
		var score float64
		if err := r.Scan(&id, &question, &score); err != nil {
			return err
		}
		student := dm.StudentByID(id)
		limit, known := limits[question]
		if student == nil || !known || !student.IsSubmitted || student.NotSubmitted || !finite(score) || score < 0 || score > limit {
			return errors.New("invalid SQLite mark")
		}
		student.Grades[question] = score
		return nil
	}); err != nil {
		return err
	}
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema >= 3 {
		if err := loadRows(db, "SELECT student_id,question,note FROM question_note", func(r *sql.Rows) error {
			var id, question, note string
			if err := r.Scan(&id, &question, &note); err != nil {
				return err
			}
			return dm.restoreQuestionNote(id, question, note)
		}); err != nil {
			return err
		}
	}
	dm.documentLinks = map[string]DocumentChoice{}
	if err = loadRows(db, "SELECT student_id,name,version FROM document_link", func(r *sql.Rows) error {
		var id string
		var choice DocumentChoice
		if err := r.Scan(&id, &choice.Name, &choice.Version); err != nil {
			return err
		}
		if dm.StudentByID(id) == nil {
			return errors.New("invalid SQLite document owner")
		}
		dm.documentLinks[id] = choice
		return nil
	}); err != nil {
		return err
	}
	if err = validateDocumentLinks(dm.documentLinks); err != nil {
		return err
	}
	for _, student := range dm.Students {
		// Use rubric order for the same floating-point total as the grading screen.
		for _, q := range dm.Questions {
			if score, ok := student.Grades[q].(float64); ok {
				student.TotalScore += score
			}
		}
	}
	dm.recalcFullyGraded()
	return dm.matchDocuments()
}

func finite(number float64) bool {
	return !math.IsNaN(number) && !math.IsInf(number, 0)
}

func sqliteTransaction(db *sql.DB, operation func(*sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := operation(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func insertMarks(tx *sql.Tx, student *models.Student) error {
	for question, value := range student.Grades {
		if score, ok := value.(float64); ok {
			if _, err := tx.Exec("INSERT INTO mark (student_id,question,score) VALUES (?,?,?)", student.ID, question, score); err != nil {
				return err
			}
		}
	}
	return nil
}

func createSQLite(path string, dm *DataManager) error {
	// Pre-create with restricted permissions before the driver opens it.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := openSQLite(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	return sqliteTransaction(db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(schemaV1); err != nil {
			return err
		}
		if err := upgradeHistory(tx); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO assignment(folder) VALUES (?)", filepath.Base(dm.AssignmentDir)); err != nil {
			return err
		}
		for i, q := range dm.Questions {
			if _, err := tx.Exec("INSERT INTO rubric (name,position,maximum) VALUES (?,?,?)", q, i, dm.MaxGrades[i]); err != nil {
				return err
			}
		}
		for _, s := range dm.Students {
			if _, err := tx.Exec(`INSERT INTO student (id,position,given_name,family_name,submitted,absent,flagged,description,version) VALUES (?,?,?,?,?,?,?,?,1)`,
				s.ID, s.Index, s.Name, s.Surname, s.IsSubmitted, s.NotSubmitted, s.Flagged, s.Description); err != nil {
				return err
			}
			if err := insertMarks(tx, s); err != nil {
				return err
			}
			if err := insertQuestionNotes(tx, s); err != nil {
				return err
			}
		}
		for id, choice := range dm.documentLinks {
			if _, err := tx.Exec("INSERT INTO document_link (student_id,name,version) VALUES (?,?,?)", id, choice.Name, choice.Version); err != nil {
				return err
			}
		}
		return nil
	})
}

func (dm *DataManager) changeSQLiteStudent(id string, apply func(*sql.Tx) error) error {
	db, err := openSQLite(dm.sqlitePath(), "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	if err = verifySchema(db, filepath.Base(dm.AssignmentDir)); err != nil {
		return err
	}
	err = sqliteTransaction(db, func(tx *sql.Tx) error {
		if err := upgradeHistory(tx); err != nil {
			return err
		}
		bumped, err := tx.Exec("UPDATE student SET version=version+1 WHERE id=? AND version=?", id, dm.sqliteVersions[id])
		if err != nil {
			return err
		}
		count, err := bumped.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrRecordConflict
		}
		return apply(tx)
	})
	if err == nil {
		dm.sqliteVersions[id]++
	}
	return err
}

func (dm *DataManager) saveSQLiteStudent(before, row *models.Student, action string, source int64, actor AuditActor) error {
	return dm.changeSQLiteStudent(row.ID, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE student SET submitted=?,absent=?,flagged=?,description=? WHERE id=?",
			row.IsSubmitted, row.NotSubmitted, row.Flagged, row.Description, row.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM mark WHERE student_id=?", row.ID); err != nil {
			return err
		}
		if err := insertMarks(tx, row); err != nil {
			return err
		}
		if !maps.Equal(before.QuestionNotes, row.QuestionNotes) {
			if _, err := tx.Exec("DELETE FROM question_note WHERE student_id=?", row.ID); err != nil {
				return err
			}
			if err := insertQuestionNotes(tx, row); err != nil {
				return err
			}
		}
		return dm.recordEvent(tx, row.ID, action, source, actor, gradeSnapshot(before), gradeSnapshot(row))
	})
}

func (dm *DataManager) saveSQLiteLink(id string, choice DocumentChoice) error {
	return dm.changeSQLiteStudent(id, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO document_link(student_id,name,version) VALUES (?,?,?)
     ON CONFLICT(student_id) DO UPDATE SET name=excluded.name,version=excluded.version`, id, choice.Name, choice.Version)
		return err
	})
}
