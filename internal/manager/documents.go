package manager

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrDocumentChanged  = errors.New("PDF changed or is unavailable. Preview it again.")
	ErrDocumentAssigned = errors.New("PDF is already linked to another student.")
)

type DocumentChoice struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type documentLinks struct {
	Schema   int                       `json:"schema"`
	Students map[string]DocumentChoice `json:"students"`
}

type DocumentOption struct {
	Name     string `json:"name"`
	LinkedTo string `json:"linked_to,omitempty"`
}

func (dm *DataManager) linkPath() string {
	return filepath.Join(dm.OutputDir, "document-links.json")
}

func (dm *DataManager) loadDocumentLinks() error {
	path := dm.linkPath()
	if err := rejectLink(path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, backupErr := os.Lstat(path + ".bak"); !errors.Is(backupErr, os.ErrNotExist) {
			return errors.New("document link backup exists without a primary file")
		}
		dm.documentLinks = make(map[string]DocumentChoice)
		return nil
	}
	if err != nil {
		return err
	}
	var saved documentLinks
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if saved.Schema != 1 || saved.Students == nil {
		return errors.New("unsupported document link format")
	}
	if err := validateDocumentLinks(saved.Students); err != nil {
		return err
	}
	dm.documentLinks = saved.Students
	return nil
}

func validateDocumentLinks(links map[string]DocumentChoice) error {
	claimed := make(map[string]bool)
	for _, link := range links {
		if link == (DocumentChoice{}) { // Explicitly detached.
			continue
		}
		hash, err := hex.DecodeString(link.Version)
		key := strings.ToLower(link.Name)
		if !validPDFName(link.Name) || len(hash) != sha256.Size || err != nil || claimed[key] {
			return errors.New("invalid or duplicate document link")
		}
		claimed[key] = true
	}
	return nil
}

func validPDFName(name string) bool {
	return validComponent(name) && strings.EqualFold(filepath.Ext(name), ".pdf")
}

func (dm *DataManager) DocumentOptions(id string) ([]DocumentOption, error) {
	entries, err := os.ReadDir(dm.PDFDir)
	if err != nil {
		return nil, err
	}
	options := make([]DocumentOption, 0)
	for _, entry := range entries {
		if entry.Type().IsRegular() && validPDFName(entry.Name()) {
			options = append(options, DocumentOption{Name: entry.Name(), LinkedTo: dm.documentOwner(entry.Name(), id)})
		}
	}
	return options, nil
}

func (dm *DataManager) documentOwner(name, except string) string {
	for id, link := range dm.documentLinks {
		if id != except && strings.EqualFold(link.Name, name) {
			return id
		}
	}
	for _, student := range dm.Students {
		if student.ID != except && student.HasPDF && strings.EqualFold(filepath.Base(student.PDFPath), name) {
			return student.ID
		}
	}
	return ""
}

func (dm *DataManager) ReadPDF(name string) ([]byte, string, time.Time, error) {
	if !validPDFName(name) {
		return nil, "", time.Time{}, ErrDocumentChanged
	}
	root, err := os.OpenRoot(dm.PDFDir)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, "", time.Time{}, ErrDocumentChanged
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPDF+1))
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if len(data) > maxPDF || !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
		return nil, "", time.Time{}, ErrDocumentChanged
	}
	hash := sha256.Sum256(data)
	return data, hex.EncodeToString(hash[:]), info.ModTime(), nil
}

func (dm *DataManager) PreviewDocument(id, name string) ([]byte, string, time.Time, error) {
	if owner := dm.documentOwner(name, id); owner != "" {
		return nil, "", time.Time{}, ErrDocumentAssigned
	}
	return dm.ReadPDF(name)
}

func (dm *DataManager) ChangeDocument(id string, choice DocumentChoice) error {
	student := dm.StudentByID(id)
	if student == nil {
		return os.ErrNotExist
	}
	if choice != (DocumentChoice{}) {
		_, version, _, err := dm.PreviewDocument(id, choice.Name)
		if err != nil {
			return err
		}
		if version != choice.Version {
			return ErrDocumentChanged
		}
	}

	next := maps.Clone(dm.documentLinks)
	if next == nil {
		next = make(map[string]DocumentChoice)
	}
	next[id] = choice
	if dm.sqliteVersions != nil {
		if err := dm.saveSQLiteLink(id, choice); err != nil {
			return err
		}
	} else if err := dm.writeDocumentLinks(next); err != nil {
		return err
	}

	dm.documentLinks = next
	student.HasPDF = choice.Name != ""
	student.PDFPath = ""
	if student.HasPDF {
		student.PDFPath = filepath.Join(dm.PDFDir, choice.Name)
	}
	return nil
}

func (dm *DataManager) writeDocumentLinks(next map[string]DocumentChoice) error {
	path := dm.linkPath()
	if err := rejectLink(path); err != nil {
		return err
	}
	return snapshot(path, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(documentLinks{Schema: 1, Students: next})
	})
}

func (dm *DataManager) DocumentChoice(id string) (DocumentChoice, bool) {
	choice, ok := dm.documentLinks[id]
	return choice, ok
}

func (dm *DataManager) UploadDocument(id string, src io.Reader) error {
	name := id + ".pdf"
	if owner := dm.documentOwner(name, id); owner != "" {
		return ErrDocumentAssigned
	}
	if err := SavePDFToDir(src, dm.PDFDir, name); err != nil {
		return err
	}
	_, version, _, err := dm.ReadPDF(name)
	if err == nil {
		err = dm.ChangeDocument(id, DocumentChoice{Name: name, Version: version})
	}
	if err != nil {
		return errors.Join(err, os.Remove(filepath.Join(dm.PDFDir, name)))
	}
	return nil
}
