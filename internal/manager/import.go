package manager

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"grader/internal/utils"
)

const CSVLimit = 8 << 20

var studentFields = [][]string{{"نام", "first name", "firstname"}, {"نام خانوادگی", "last name", "lastname", "surname"}, {"نام کاربری", "username", "student id", "id number"}}
var rubricFields = [][]string{{"question", "سوال", "سؤال"}, {"max grade", "max score", "بارم", "حداکثر نمره", "سقف"}}

func parseInput(kind string, src io.Reader) ([][]string, error) {
	fields := studentFields
	if kind == "rubric" {
		fields = rubricFields
	} else if kind != "students" {
		return nil, errors.New("unknown CSV kind")
	}
	raw, err := io.ReadAll(io.LimitReader(src, CSVLimit+1))
	if err != nil || len(raw) > CSVLimit || !utf8.Valid(raw) || bytes.ContainsRune(raw, 0) {
		return nil, errors.New("expected UTF-8 CSV up to 8 MiB")
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte(bom))))
	header, err := reader.Read()
	if err != nil {
		return nil, errors.New("row 1: missing or invalid header")
	}
	columns := make([]int, len(fields))
	for i, aliases := range fields {
		columns[i] = -1
		for col, label := range header {
			for _, alias := range aliases {
				if strings.EqualFold(strings.TrimSpace(label), alias) {
					if columns[i] >= 0 {
						return nil, fmt.Errorf("row 1: conflicting columns for %s", aliases[0])
					}
					columns[i] = col
				}
			}
		}
		if columns[i] < 0 {
			return nil, fmt.Errorf("row 1: missing %s", aliases[0])
		}
	}
	rows := [][]string{}
	seen := map[string]bool{}
	for n := 2; ; n++ {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", n, err)
		}
		row := make([]string, len(columns))
		for i, col := range columns {
			row[i] = strings.TrimSpace(record[col])
			if row[i] == "" {
				return nil, fmt.Errorf("row %d: missing %s", n, fields[i][0])
			}
		}
		var key string
		if kind == "rubric" {
			key = row[0]
			switch key {
			case "First Name", "Last Name", "Student ID", "Total Score", "Description", "Flagged", "Fully Graded", "Not Submitted", "_Submitted", "__proto__", "constructor", "prototype":
				return nil, fmt.Errorf("row %d: reserved question name", n)
			}
			limit, err := strconv.ParseFloat(row[1], 64)
			if err != nil || math.IsNaN(limit) || math.IsInf(limit, 0) || limit <= 0 {
				return nil, fmt.Errorf("row %d: invalid maximum", n)
			}
		} else {
			key = utils.CleanID(row[2])
			if key == "" || key == missingID || strings.ContainsAny(key, "/\\") || key == "." || key == ".." {
				return nil, fmt.Errorf("row %d: invalid student ID", n)
			}
		}
		if seen[key] {
			return nil, fmt.Errorf("row %d: duplicate identifier or question", n)
		}
		seen[key] = true
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errors.New("no data rows")
	}
	return rows, nil
}

func readInput(dir, kind string) ([][]string, error) {
	f, err := os.Open(filepath.Join(dir, kind+".csv"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseInput(kind, f)
}

func ImportCSV(root, kind string, data []byte, preview bool) (int, error) {
	active, err := newManager(root).sqliteActive()
	if err != nil {
		return 0, err
	}
	if active {
		return 0, errors.New("this assignment uses SQLite; roll back before changing the roster or rubric")
	}

	rows, err := parseInput(kind, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	dest := filepath.Join(root, dataDir, kind+".csv")
	old, err := os.ReadFile(dest)
	if err == nil && bytes.Equal(data, old) {
		return len(rows), nil
	}
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	for _, report := range []string{"grades.csv", "grades.csv.bak", "grades.xlsx"} {
		if _, err := os.Stat(filepath.Join(root, outputDir, report)); !os.IsNotExist(err) {
			return 0, errors.New("saved grades exist. Create a separate assignment to change these inputs")
		}
	}
	if preview {
		return len(rows), nil
	}
	return len(rows), snapshot(dest, func(dst io.Writer) error { _, err := dst.Write(data); return err })
}
