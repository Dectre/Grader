package manager

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"grader/internal/models"
)

func nameKey(value string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ي', 'ى':
			return 'ی'
		case 'ك':
			return 'ک'
		case '_', '\u200c':
			return -1
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, value)
}

// Build both indexes once. Accept a unique candidate or verified copies of
// the canonical ID-based file. Never break ties by modification time.
func (dm *DataManager) matchDocuments() error {
	byID := map[string]*models.Student{}
	byName := map[string][]*models.Student{}
	for _, s := range dm.Students {
		byID[s.ID] = s
		name := nameKey(s.Name + s.Surname)
		byName[name] = append(byName[name], s)
	}
	reserved := make(map[string]bool)
	for id, choice := range dm.documentLinks {
		if choice.Name == "" {
			continue
		}
		reserved[strings.ToLower(choice.Name)] = true
		if student := byID[id]; student != nil {
			if _, version, _, err := dm.ReadPDF(choice.Name); err == nil && version == choice.Version {
				student.PDFPath = filepath.Join(dm.PDFDir, choice.Name)
				student.HasPDF = true
			}
		}
	}
	entries, err := os.ReadDir(dm.PDFDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	matches := map[*models.Student][]string{}
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if reserved[strings.ToLower(entry.Name())] || !entry.Type().IsRegular() || !strings.EqualFold(ext, ".pdf") {
			continue
		}
		stem := strings.TrimSuffix(entry.Name(), ext)
		// Moodle participant numbers are not student IDs.
		prefix, tail, moodle := strings.Cut(stem, "_assignsubmission_file_")
		if moodle {
			if i := strings.LastIndexByte(prefix, '_'); i >= 0 {
				prefix = prefix[:i]
			}
			stem = prefix + "__" + tail
		}
		var owner *models.Student
		conflict := false
		accept := func(s *models.Student) {
			if s == nil {
				return
			}
			if owner != nil && owner != s {
				conflict = true
			}
			owner = s
		}
		for _, part := range strings.Split(stem, "__") {
			accept(byID[part])
			words := strings.FieldsFunc(part, func(r rune) bool { return r == '_' || unicode.IsSpace(r) })
			var name []string
			for _, token := range words {
				if s := byID[token]; s != nil {
					accept(s)
				} else {
					name = append(name, token)
				}
			}
			candidates := byName[nameKey(strings.Join(name, ""))]
			if len(candidates) == 1 {
				accept(candidates[0])
			}
			if len(candidates) > 1 {
				found := false
				for _, candidate := range candidates {
					if owner == candidate {
						found = true
					}
				}
				if !found {
					conflict = true
				}
			}
		}
		if owner != nil && !conflict {
			matches[owner] = append(matches[owner], entry.Name())
		}
	}
	for s, files := range matches {
		if _, override := dm.documentLinks[s.ID]; override {
			continue
		}
		if name := dm.matchCandidate(s.ID, files); name != "" {
			s.PDFPath = filepath.Join(dm.PDFDir, name)
			s.HasPDF = true
		}
	}
	return nil
}

func (dm *DataManager) matchCandidate(id string, files []string) string {
	if len(files) == 1 {
		return files[0]
	}

	var canonical string
	for _, name := range files {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if stem == id {
			if canonical != "" {
				return ""
			}
			canonical = name
			continue
		}
		suffix, ok := strings.CutPrefix(stem, id+" (")
		number, closed := strings.CutSuffix(suffix, ")")
		if !ok || !closed || number == "" || strings.ContainsFunc(number, func(r rune) bool { return r < '0' || r > '9' }) {
			return ""
		}
	}
	if canonical == "" {
		return ""
	}

	// Only Windows-style copies with the same PDF contents are equivalent.
	_, version, _, err := dm.ReadPDF(canonical)
	if err != nil {
		return ""
	}
	for _, name := range files {
		if name == canonical {
			continue
		}
		_, copyVersion, _, err := dm.ReadPDF(name)
		if err != nil || copyVersion != version {
			return ""
		}
	}
	return canonical
}
