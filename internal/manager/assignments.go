package manager

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const assignmentsDir = "Assignments"

var ErrAssignmentFolderMissing = errors.New("assignment folder is missing")

type Assignment struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Folder     string `json:"folder"`
	Type       string `json:"type"`
	CreatedAt  string `json:"created_at"`
	ModifiedAt string `json:"modified_at"`
	Archived   bool   `json:"archived,omitempty"`
}

type registry struct {
	Assignments []Assignment `json:"assignments"`
}

func registryPath() string        { return filepath.Join(assignmentsDir, "assignments.json") }
func (a Assignment) Path() string { return filepath.Join(assignmentsDir, a.Folder) }

func validComponent(name string) bool {
	if !filepath.IsLocal(name) || strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") ||
		strings.ContainsAny(name, `<>:"/\|?*#%`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

func rejectLink(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("linked data paths are not supported")
	}
	return nil
}

func (a Assignment) checkPath() error {
	folder, err := os.Lstat(a.Path())
	if errors.Is(err, os.ErrNotExist) {
		return ErrAssignmentFolderMissing
	}
	if err != nil {
		return err
	}
	if !folder.IsDir() {
		return errors.New("invalid assignment folder")
	}
	for _, rel := range []string{"Data", "output", "PDFs", "Data/students.csv", "Data/rubric.csv", "output/grades.csv", "output/grades.xlsx", "output/grades.csv.bak"} {
		if err := rejectLink(filepath.Join(a.Path(), rel)); err != nil {
			return err
		}
	}
	return nil
}

func saveRegistry(r registry) error {
	return snapshot(registryPath(), func(w io.Writer) error {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	})
}

func loadRegistry() (registry, error) { return readRegistry(true) }

func readRegistry(writeUpgrade bool) (registry, error) {
	var r registry
	if err := rejectLink(assignmentsDir); err != nil {
		return r, err
	}
	if writeUpgrade {
		if err := os.MkdirAll(assignmentsDir, 0700); err != nil {
			return r, err
		}
	}
	if err := rejectLink(registryPath()); err != nil {
		return r, err
	}
	data, err := os.ReadFile(registryPath())
	migrate := false
	switch {
	case os.IsNotExist(err):
		for _, suffix := range []string{".bak", ".legacy"} {
			if _, err := os.Lstat(registryPath() + suffix); !errors.Is(err, os.ErrNotExist) {
				return r, errors.New("missing registry, check backup")
			}
		}
		entries, err := os.ReadDir(assignmentsDir)
		if err != nil {
			return r, err
		}
		r.Assignments = []Assignment{}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			info, err := os.Lstat(filepath.Join(assignmentsDir, entry.Name(), "Data"))
			if err == nil && info.IsDir() {
				r.Assignments = append(r.Assignments, newAssignment(entry.Name()))
			}
		}
		migrate = true
	case err != nil:
		return r, err
	default:
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) != nil || raw["assignments"] == nil || json.Unmarshal(data, &r) != nil {
			return r, errors.New("invalid registry, restore from backup")
		}
	}
	ids, names, folders := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range r.Assignments {
		a := &r.Assignments[i]
		if a.ID == "" && a.Folder == "" {
			a.ID = rand.Text()
			a.Folder = a.Name
			migrate = true
		}
		key, folder := strings.ToLower(a.Name), strings.ToLower(a.Folder)
		if !validComponent(a.ID) || !validComponent(a.Name) || !validComponent(a.Folder) || ids[a.ID] || folders[folder] || (!a.Archived && names[key]) {
			return r, errors.New("invalid or duplicate assignment")
		}
		ids[a.ID], folders[folder] = true, true
		if !a.Archived {
			names[key] = true
		}
	}
	if migrate && writeUpgrade {
		if data != nil {
			if err := preserveLegacyRegistry(data); err != nil {
				return r, err
			}
		}
		if err := saveRegistry(r); err != nil {
			return r, err
		}
	}
	return r, nil
}

// A completed backup can outlast an interruption before the registry is replaced.
func preserveLegacyRegistry(data []byte) error {
	if _, err := matchingRegistryBackup(registryPath()+".bak", data); err != nil {
		return err
	}
	path := registryPath() + ".legacy"
	exists, err := matchingRegistryBackup(path, data)
	if err != nil || exists {
		return err
	}
	return replaceFile(path, func(dst io.Writer) error {
		_, err := dst.Write(data)
		return err
	})
}

func matchingRegistryBackup(path string, data []byte) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	conflict := errors.New("registry backup conflicts with current registry: " + filepath.Base(path))
	if !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
		return false, conflict
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(saved, data) {
		return false, conflict
	}
	return true, nil
}

func newAssignment(name string) Assignment {
	now := time.Now().Format(time.RFC3339)
	return Assignment{ID: rand.Text(), Name: name, Folder: name, Type: "pdf", CreatedAt: now, ModifiedAt: now}
}

func GetAssignments() ([]Assignment, error) {
	r, err := loadRegistry()
	if err != nil {
		return nil, err
	}
	list := []Assignment{}
	for _, a := range r.Assignments {
		if !a.Archived {
			list = append(list, a)
		}
	}
	return list, nil
}

func ResolveAssignment(id string) (Assignment, error) {
	entries, err := GetAssignments()
	if err != nil {
		return Assignment{}, err
	}
	for _, a := range entries {
		if a.ID == id {
			return a, a.checkPath()
		}
	}
	return Assignment{}, os.ErrNotExist
}

func CreateAssignment(name string) (Assignment, error) {
	if !validComponent(name) {
		return Assignment{}, errors.New("invalid assignment name")
	}
	r, err := loadRegistry()
	if err != nil {
		return Assignment{}, err
	}
	a := newAssignment(name)
	for _, other := range r.Assignments {
		if !other.Archived && strings.EqualFold(other.Name, name) {
			return Assignment{}, errors.New("duplicate")
		}
		if strings.EqualFold(other.Folder, name) {
			a.Folder = a.ID
		}
	}
	if err := os.Mkdir(a.Path(), 0700); err != nil {
		return Assignment{}, err
	}
	for _, dir := range []string{"Data", "PDFs", "output"} {
		if err := os.Mkdir(filepath.Join(a.Path(), dir), 0700); err != nil {
			return Assignment{}, err
		}
	}
	r.Assignments = append(r.Assignments, a)
	return a, saveRegistry(r)
}

func modifyAssignment(id string, change func(*Assignment)) error {
	r, err := loadRegistry()
	if err != nil {
		return err
	}
	for i, a := range r.Assignments {
		if a.ID == id && !a.Archived {
			change(&r.Assignments[i])
			r.Assignments[i].ModifiedAt = time.Now().Format(time.RFC3339)
			return saveRegistry(r)
		}
	}
	return os.ErrNotExist
}

func DeleteAssignment(id string) error {
	return modifyAssignment(id, func(a *Assignment) { a.Archived = true })
}

func RenameAssignment(id, name string) error {
	if !validComponent(name) {
		return errors.New("invalid name")
	}
	entries, err := GetAssignments()
	if err != nil {
		return err
	}
	for _, a := range entries {
		if a.ID != id && strings.EqualFold(name, a.Name) {
			return errors.New("duplicate")
		}
	}
	return modifyAssignment(id, func(a *Assignment) { a.Name = name })
}

func (dm *DataManager) Touch() error {
	entries, err := GetAssignments()
	if err != nil {
		return err
	}
	for _, a := range entries {
		if a.Folder == filepath.Base(dm.AssignmentDir) {
			return modifyAssignment(a.ID, func(*Assignment) {})
		}
	}
	return os.ErrNotExist
}
