package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

var ErrDraftConflict = errors.New("Draft changed in another tab. Review it before replacing it.")

type Draft struct {
	ID            string            `json:"id"`
	Base          string            `json:"base"`
	SavedAt       time.Time         `json:"saved_at"`
	Grades        map[string]any    `json:"grades"`
	QuestionNotes map[string]string `json:"question_notes,omitempty"`
	Comments      string            `json:"comments"`
	NotSubmitted  bool              `json:"not_submitted"`
}

func (dm *DataManager) draftPath(id string) string {
	hash := sha256.Sum256([]byte(id))
	return filepath.Join(dm.OutputDir, "draft-"+hex.EncodeToString(hash[:])+".json")
}

func (dm *DataManager) ReadDraft(id string) (*Draft, error) {
	path := dm.draftPath(id)
	if err := rejectLink(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	decoder := json.NewDecoder(io.LimitReader(f, 2<<20))
	var d Draft
	if decoder.Decode(&d) != nil || d.ID == "" || d.Base == "" || d.Grades == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid draft file")
	}
	return &d, nil
}

func (dm *DataManager) SaveDraft(id, expected string, next *Draft) error {
	current, err := dm.ReadDraft(id)
	if err != nil {
		return err
	}
	currentID := ""
	if current != nil {
		currentID = current.ID
	}
	if currentID != expected {
		return ErrDraftConflict
	}
	path := dm.draftPath(id)
	if next == nil {
		if current == nil {
			return nil
		}
		return os.Remove(path)
	}
	return replaceFile(path, func(w io.Writer) error { return json.NewEncoder(w).Encode(next) })
}
