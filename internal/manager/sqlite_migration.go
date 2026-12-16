package manager

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
)

type SnapshotCounts struct {
	Students   int     `json:"students"`
	Questions  int     `json:"questions"`
	Marks      int     `json:"marks"`
	Submitted  int     `json:"submitted"`
	Absent     int     `json:"absent"`
	Flagged    int     `json:"flagged"`
	LinkedPDFs int     `json:"linked_pdfs"`
	Total      float64 `json:"sum_of_marks"`
}

type MigrationReport struct {
	Assignment  string         `json:"assignment"`
	Folder      string         `json:"folder"`
	Source      string         `json:"source"`
	Result      string         `json:"result"`
	Before      SnapshotCounts `json:"before"`
	After       SnapshotCounts `json:"after"`
	Differences []string       `json:"differences"`
	Backup      string         `json:"backup,omitempty"`
	Database    string         `json:"database,omitempty"`
}

func counts(dm *DataManager) SnapshotCounts {
	c := SnapshotCounts{Students: len(dm.Students), Questions: len(dm.Questions)}
	for _, s := range dm.Students {
		if s.IsSubmitted {
			c.Submitted++
		}
		if s.NotSubmitted {
			c.Absent++
		}
		if s.Flagged {
			c.Flagged++
		}
		if s.HasPDF {
			c.LinkedPDFs++
		}
		for _, q := range dm.Questions {
			if mark, ok := s.Grades[q].(float64); ok {
				c.Marks++
				c.Total += mark
			}
		}
	}
	return c
}

func compareSnapshots(before, after *DataManager) []string {
	differences := []string{}
	if !reflect.DeepEqual(before.Questions, after.Questions) || !reflect.DeepEqual(before.MaxGrades, after.MaxGrades) {
		differences = append(differences, "rubric changed")
	}
	if len(before.Students) != len(after.Students) {
		differences = append(differences, "student count changed")
	}
	for i := range min(len(before.Students), len(after.Students)) {
		left, right := before.Students[i], after.Students[i]
		if !reflect.DeepEqual(left, right) {
			differences = append(differences, fmt.Sprintf("student %s differs in identity, grading state or document", left.ID))
		}
	}
	if !reflect.DeepEqual(before.documentLinks, after.documentLinks) {
		differences = append(differences, "manual document links changed")
	}
	return differences
}

func migrationAssignment(key string) (Assignment, error) {
	r, err := readRegistry(false)
	if err != nil {
		return Assignment{}, err
	}
	for _, a := range r.Assignments {
		if a.ID == key && !a.Archived {
			return a, a.checkPath()
		}
	}
	for _, a := range r.Assignments {
		if a.Name == key && !a.Archived {
			return a, a.checkPath()
		}
	}
	return Assignment{}, fmt.Errorf("assignment %q was not found", key)
}

// MigrateSQLite runs while the launcher holds the same data-directory lock
// as interactive grading. A published sqlite directory always contains a
// complete database. A missing database inside it is an error at startup.
func MigrateSQLite(action, key string) (MigrationReport, error) {
	if action != "preview" && action != "apply" && action != "rollback" {
		return MigrationReport{}, errors.New("use preview, apply or rollback")
	}
	if key == "" {
		return MigrationReport{}, errors.New("specify an assignment name or ID")
	}
	assignment, err := migrationAssignment(key)
	if err != nil {
		return MigrationReport{}, err
	}
	dm := newManager(assignment.Path())
	report := MigrationReport{Assignment: assignment.Name, Folder: assignment.Folder, Differences: []string{}}
	active, err := dm.sqliteActive()
	if err != nil {
		return report, err
	}
	if active {
		if err := dm.loadSQLite(dm.sqlitePath()); err != nil {
			return report, err
		}
		report.Source = "sqlite"
		report.Database = dm.sqlitePath()
		report.Before = counts(dm)
		report.After = report.Before
		if action == "rollback" {
			return rollbackSQLite(dm, report)
		}
		report.Result = "already migrated"
		return report, nil
	}
	if action == "rollback" {
		return report, errors.New("assignment is using legacy storage")
	}
	if err := dm.loadLegacy(); err != nil {
		return report, fmt.Errorf("read legacy assignment: %w", err)
	}
	report.Source = "roster and rubric"
	if _, err := os.Stat(dm.CSVPath); err == nil {
		report.Source = "CSV"
	} else if _, err := os.Stat(dm.ExcelPath); err == nil {
		report.Source = "Excel"
	}
	report.Before = counts(dm)

	if action == "apply" {
		if err := os.MkdirAll(dm.OutputDir, dirPerm); err != nil {
			return report, err
		}
		report.Backup, err = backupLegacy(dm, "before-sqlite-")
		if err != nil {
			return report, fmt.Errorf("create legacy backup: %w", err)
		}
	}

	dir := ""
	if action == "apply" {
		dir = dm.OutputDir
	}
	stage, err := os.MkdirTemp(dir, "grader-sqlite-")
	if err != nil {
		return report, err
	}
	path := filepath.Join(stage, "grades.sqlite")
	defer func() {
		for _, name := range []string{"grades.sqlite", "grades.sqlite-journal", "migration.json"} {
			_ = os.Remove(filepath.Join(stage, name))
		}
		_ = os.Remove(stage)
	}()
	if err := createSQLite(path, dm); err != nil {
		return report, fmt.Errorf("build SQLite snapshot: %w", err)
	}
	reopened := newManager(dm.AssignmentDir)
	if err := reopened.loadSQLite(path); err != nil {
		return report, fmt.Errorf("reopen SQLite snapshot: %w", err)
	}
	report.After = counts(reopened)
	report.Differences = compareSnapshots(dm, reopened)
	if len(report.Differences) != 0 {
		return report, errors.New("migration comparisons failed")
	}
	if action == "preview" {
		report.Result = "preview only"
		return report, nil
	}
	report.Result = "migrated"
	report.Database = dm.sqlitePath()
	if err = replaceFile(filepath.Join(stage, "migration.json"), func(w io.Writer) error {
		return json.NewEncoder(w).Encode(report)
	}); err != nil {
		return report, err
	}
	if err = os.Rename(stage, dm.sqliteDir()); err != nil {
		return report, fmt.Errorf("activate SQLite snapshot: %w", err)
	}
	return report, nil
}

func backupLegacy(dm *DataManager, prefix string) (string, error) {
	dir, err := os.MkdirTemp(dm.OutputDir, prefix)
	if err != nil {
		return "", err
	}
	manifest := map[string]string{}
	for name, source := range map[string]string{
		"assignments.json":        registryPath(),
		"students.csv":            filepath.Join(dm.DataDir, "students.csv"),
		"rubric.csv":              filepath.Join(dm.DataDir, "rubric.csv"),
		"grades.csv":              dm.CSVPath,
		"grades.csv.bak":          dm.CSVPath + ".bak",
		"grades.xlsx":             dm.ExcelPath,
		"document-links.json":     dm.linkPath(),
		"document-links.json.bak": dm.linkPath() + ".bak",
	} {
		if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
			continue
		}
		hash, err := copyForBackup(source, filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		manifest[name] = hash
	}
	if err = replaceFile(filepath.Join(dir, "sha256.json"), func(w io.Writer) error {
		return json.NewEncoder(w).Encode(manifest)
	}); err != nil {
		return "", err
	}
	return dir, nil
}

func copyForBackup(source, target string) (string, error) {
	if err := rejectLink(source); err != nil {
		return "", err
	}
	f, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if err = replaceFile(target, func(w io.Writer) error {
		_, err := io.Copy(io.MultiWriter(w, hash), f)
		return err
	}); err != nil {
		return "", err
	}
	copy, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer copy.Close()
	after := sha256.New()
	if _, err = io.Copy(after, copy); err != nil {
		return "", err
	}
	if !reflect.DeepEqual(hash.Sum(nil), after.Sum(nil)) {
		return "", errors.New("backup checksum mismatch")
	}
	return fmt.Sprintf("%x", after.Sum(nil)), nil
}

func writeLegacyCSV(path string, header []string, rows func(func([]string) error) error) error {
	return replaceFile(path, func(w io.Writer) error {
		writer := csv.NewWriter(w)
		if err := writer.Write(header); err != nil {
			return err
		}
		if err := rows(writer.Write); err != nil {
			return err
		}
		writer.Flush()
		return writer.Error()
	})
}

func rollbackSQLite(dm *DataManager, report MigrationReport) (MigrationReport, error) {
	backup, err := backupLegacy(dm, "before-rollback-")
	if err != nil {
		return report, err
	}
	report.Backup = backup
	if err = os.MkdirAll(dm.DataDir, dirPerm); err != nil {
		return report, err
	}
	if err = writeLegacyCSV(filepath.Join(dm.DataDir, "students.csv"), []string{"First Name", "Last Name", "Username"}, func(write func([]string) error) error {
		for _, s := range dm.Students {
			if err := write([]string{s.Name, s.Surname, s.ID}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return report, err
	}
	if err = writeLegacyCSV(filepath.Join(dm.DataDir, "rubric.csv"), []string{"Question", "Max Grade"}, func(write func([]string) error) error {
		for i, q := range dm.Questions {
			if err := write([]string{q, strconv.FormatFloat(dm.MaxGrades[i], 'g', -1, 64)}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return report, err
	}
	if err = dm.writeCSVReport(); err != nil {
		return report, err
	}
	if err = dm.writeDocumentLinks(dm.documentLinks); err != nil {
		return report, err
	}
	// SQLite remains active throughout backup and all legacy-file writes.
	legacy := newManager(dm.AssignmentDir)
	if err = legacy.loadLegacy(); err != nil {
		return report, err
	}
	report.After = counts(legacy)
	report.Differences = compareSnapshots(dm, legacy)
	if len(report.Differences) != 0 {
		return report, errors.New("rollback comparisons failed, SQLite is still active")
	}
	archive := filepath.Join(backup, "sqlite")
	if err = os.Rename(dm.sqliteDir(), archive); err != nil {
		return report, err
	}
	report.Result = "rolled back"
	report.Database = filepath.Join(archive, "grades.sqlite")
	return report, nil
}
