package manager

import (
	"os"
	"testing"
)

func TestRegistryUpgradeRenameAndArchive(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("Assignments/HW9/Data", 0700); err != nil {
		t.Fatal(err)
	}
	const old = `{"assignments":[{"name":"HW9","type":"pdf"}]}`
	if err := os.WriteFile(registryPath(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := GetAssignments()
	if err != nil || len(entries) != 1 || entries[0].ID == "" {
		t.Fatal(entries, err)
	}
	backup, err := os.ReadFile(registryPath() + ".bak")
	if err != nil || string(backup) != old {
		t.Fatal("migration backup", err)
	}
	id := entries[0].ID
	if err := RenameAssignment(id, "Renamed"); err != nil {
		t.Fatal(err)
	}
	item, err := ResolveAssignment(id)
	if err != nil || item.Name != "Renamed" || item.Folder != "HW9" {
		t.Fatal(item, err)
	}
	if _, err := CreateAssignment("renamed"); err == nil {
		t.Error("case duplicate")
	}
	if err := DeleteAssignment(id); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAssignment(id); err == nil {
		t.Error("archived assignment is active")
	}
	if _, err := os.Stat("Assignments/HW9/Data"); err != nil {
		t.Fatal("archive removed files")
	}
}

func TestRejectInvalidNamesAndDamagedRegistry(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"..", "../escape", "a/b", `a\b`, ".", "x:stream", "CON", "trailing."} {
		if _, err := CreateAssignment(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if err := os.MkdirAll("Assignments", 0700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{", "{}", "null", `{"assignments":[{"name":".."}]}`} {
		if err := os.WriteFile(registryPath(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := CreateAssignment("HW10"); err == nil {
			t.Fatal("damaged registry accepted")
		}
		data, _ := os.ReadFile(registryPath())
		if string(data) != bad {
			t.Fatal("damaged registry overwritten")
		}
	}
}
