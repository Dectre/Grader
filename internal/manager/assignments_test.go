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

func TestInterruptedRegistryUpgrade(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("Assignments/HW9/Data", 0700); err != nil {
		t.Fatal(err)
	}
	const original = `{"assignments":[{"name":"HW9","type":"pdf"}]}`
	writeFixture(t, registryPath(), original)
	writeFixture(t, registryPath()+".legacy", original)
	writeFixture(t, registryPath()+".bak", original)
	items, err := GetAssignments()
	if err != nil || len(items) != 1 || items[0].ID == "" || items[0].Folder != "HW9" {
		t.Fatal("upgrade could not resume", items, err)
	}
	recovered, err := GetAssignments()
	if err != nil || len(recovered) != 1 || recovered[0].ID != items[0].ID {
		t.Fatal("upgraded ID changed across reopen", recovered, err)
	}
	if got := string(readFixture(t, registryPath()+".legacy")); got != original {
		t.Fatal("original backup changed")
	}
}

func TestRegistryBackupRequiresRecoveryWhenPrimaryIsMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("Assignments/HW9/Data", 0700); err != nil {
		t.Fatal(err)
	}
	const backup = `{"assignments":[{"name":"HW9"}]}`
	writeFixture(t, registryPath()+".legacy", backup)
	if _, err := GetAssignments(); err == nil {
		t.Fatal("new registry created despite an existing recovery backup")
	}
	if _, err := os.Stat(registryPath()); !os.IsNotExist(err) {
		t.Fatal("missing registry was replaced", err)
	}
}

func TestAssignmentWithMissingFolderDoesNotResolve(t *testing.T) {
	t.Chdir(t.TempDir())
	item, err := CreateAssignment("HW9")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(item.Path(), "Assignments/Moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAssignment(item.ID); err == nil {
		t.Fatal("missing folder accepted as a grading destination")
	}
	if _, err := os.Stat(item.Path()); !os.IsNotExist(err) {
		t.Fatal("original folder recreated", err)
	}
}

func TestConflictingRegistryBackupsArePreserved(t *testing.T) {
	for _, suffix := range []string{".legacy", ".bak"} {
		t.Run(suffix, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.MkdirAll("Assignments/HW9/Data", 0700); err != nil {
				t.Fatal(err)
			}
			const original = `{"assignments":[{"name":"HW9"}]}`
			const backup = `{"assignments":[{"name":"HW8"}]}`
			writeFixture(t, registryPath(), original)
			writeFixture(t, registryPath()+suffix, backup)
			if _, err := GetAssignments(); err == nil {
				t.Fatal("upgrade accepted the conflicting backup")
			}
			if got := string(readFixture(t, registryPath())); got != original {
				t.Fatal("original registry changed")
			}
			if got := string(readFixture(t, registryPath()+suffix)); got != backup {
				t.Fatal("conflicting backup changed")
			}
		})
	}
}
