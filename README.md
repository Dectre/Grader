<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26.5+-00ADD8?style=flat-square&logo=go&logoColor=white"/>
  <img src="https://img.shields.io/badge/Gin-Web_Framework-blue?style=flat-square"/>
  <img src="https://img.shields.io/github/v/release/Dectre/Grader?style=flat-square&color=green"/>
  <img src="https://img.shields.io/github/license/Dectre/Grader?style=flat-square"/>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey?style=flat-square"/>
</p>

<h1 align="center">📚 Grader</h1>
<p align="center"><strong>A fast, browser-based homework grading assistant built in Go</strong></p>

---

## 🎯 What is Grader?

Grader is a **zero-dependency, cross-platform desktop app** that turns the painful workflow of grading PDF submissions into a fast, keyboard-driven, one-screen experience.

It's built for teaching assistants who receive zip exports from **Moodle**, **eLearn**, or similar LMSs and need to:

- View each student's PDF submission next to the rubric,
- Type grades, descriptions, and flags,
- Export a polished Excel report with live statistics,
- Do it all — **without** juggling 30 PDF windows and a separate spreadsheet.

Written in **Go + Gin**, the UI (HTML/CSS/JS) is embedded into a **single executable** (~15 MB). No Python, no Node, no installer. Just double-click.

---

## ✨ Features

### 🗂️ Multi-Assignment System
- Each assignment lives in its own folder: `Assignments/<name>/{Data, PDFs, output}`.
- A persistent `assignments.json` registry prevents stray folders from appearing as assignments.
- Switch between assignments at any time — pick, create, rename, or delete from a single screen.

### 🌐 Web-Based Setup
- Upload `rubric.csv` and `students.csv` directly from the browser — no manual folder editing.
- Inline editor for quick paste/edit without leaving the app.
- Bulk PDF import: drop a **zip** (eLearn export) or multiple PDFs; zip entries are renamed after their parent folder automatically.

### 🖥️ Split-Screen Grading
- PDF on the right, controls on the left — always in view.
- Resizable student panel (drag the edge, touch-friendly) with auto-collapse when too small.
- Collapsible accordion sections (Info / Questions / Description).
- Collapsible top bar (`Alt+H`) for maximum PDF real-estate.

### ⌨️ Keyboard-First Workflow
A full set of typing-safe shortcuts — never reach for the mouse:

| Action | Shortcut |
|---|---|
| Next / Prev student | `PageDown` / `PageUp` |
| Next / Prev grade field | `↓`/`Enter` — `↑`/`Shift+Enter` |
| Submit | `Ctrl+Enter` |
| Submit + next student | `Ctrl+Shift+Enter` |
| Clear form | `Alt+C` |
| Did Not Submit | `Alt+X` |
| Flag for review | `F` |
| Max (focused field) | `Alt+M` |
| Lock (focused field) | `Alt+L` |
| Lock / Unlock all | `Ctrl+Shift+L` |
| Search | `/` |
| Toggle Sidebar / PDF / Stats / Theme | `Alt+B` / `Alt+P` / `Alt+S` / `Alt+T` |
| Collapse / expand top bar | `Alt+H` |
| Open shortcuts help | `?` |
| Leave field / close dialogs | `Esc` |

Shortcuts **never fire while typing** — only field navigation is active inside inputs.

### 🎨 Modern UI
- **Dark / Light theme** persisted across all screens (select page + grader).
- Smooth transitions, soft shadows, custom scrollbars, gradient accents.
- Natural alphanumeric sorting.
- Sort assignments by **Name**, **Created date**, or **Modified date** (asc/desc, remembered).
- Last-selected assignment highlighted ⭐.

### 📊 Live Statistics
- Per-question `Mean`, `Median`, `Max`, `Min`, `Count` — updated on every submission.
- Shown in a toggleable sidebar, **and** baked into the exported Excel as live formulas.

### 📥 Advanced Excel Export
- Generated `grades.xlsx` with the **Vazirmatn** Persian font, frozen panes, thick/thin borders.
- Dynamic formulas for `Total Score` (ignores "Not Submitted" students).
- Auto-stat rows (Graded Count, Mean, Median, Max, Min).
- Flagged students are highlighted yellow via conditional formatting.
- Separate `grades.csv` acts as an internal state database for persistence.

### 🔒 Per-Student Locks
- Lock individual grade fields or the description — **per student**, so locking one doesn't affect the next.
- `Max` button respects locks (won't overwrite a graded field).
- `Lock All` / `Unlock All` toggle.

### 🚩 Flags & Absent Markers
- Flag a student for review — visible in the dropdown with a 🚩 icon.
- Mark a student as "Did Not Submit" — zeroed out in totals, excluded from stats.

### 🔎 Smart Search
- Search by name, surname, or student ID.
- Inline results with RTL support for Persian names.

---

## 📁 Directory Structure

```text
GraderApp/
├── Grader.exe                    # The compiled binary
└── Assignments/
    ├── assignments.json          # Registry of assignments (auto-managed)
    ├── HW1/
    │   ├── Data/
    │   │   ├── students.csv      # Student list (Moodle export format)
    │   │   └── rubric.csv        # Questions + max scores
    │   ├── PDFs/                 # Student PDF submissions
    │   └── output/
    │       ├── grades.csv        # Internal state DB
    │       └── grades.xlsx       # Final Excel report
    └── CA2/
        └── ...                   # Another assignment
```

You don't create this structure manually — the app **prompts** you to create a new assignment via the web UI on first launch.

---

## 🚀 Quick Start

### For End Users
1. Download the latest release from [Releases](https://github.com/Dectre/Grader/releases).
2. Place `Grader.exe` (or `grader` on macOS/Linux) in any folder.
3. Double-click it. The browser opens the verified loopback address printed in the console.
4. The web UI appears. Click **Create** to make your first assignment, or pick an existing one.
5. Use the ⚙️ button to upload your `students.csv`, `rubric.csv`, and PDFs.
6. Select the assignment → start grading.

The data directory defaults to the executable folder regardless of the launch
directory. To reuse an older installation, pass `-data-dir "D:\Grading"` with
the parent folder of Assignments. No folders are moved automatically. Only
one process may open a data directory. The OS releases the lock on exit.
Use `-port 0 -no-browser` for a free local port without browser launch.
Grader listens on loopback by default.

See [desktop build and package instructions](docs/RELEASE.md) for the manual build and checksums. The embedded Inter and Vazirmatn fonts ship with their [SIL Open Font Licenses](licenses/fonts/).

### Optional LAN access

Launch with a private interface address and a trusted TLS certificate whose
subject alternative name matches that address. For a certificate issued to
a DNS name, specify that name using `-lan-host` and ensure it resolves to the
private IP from the tablet. Keep the key outside the data folder and Git.

```powershell
.\Grader.exe -lan-address 192.168.1.25:8443 -lan-cert C:\certs\grader.pem -lan-key C:\certs\grader-key.pem
```

Open **Devices** on the host. Generate a code, enter it on the tablet at the
displayed HTTPS address, refresh the host page, and approve the named device.
A code expires after five minutes, one successful request, or eight attempts.
Revoke individual devices or turn off LAN from the same page. Quitting Grader
expires every session. A running session expires after twelve hours. Local
grading runs on its loopback address while LAN is off.

Paired devices can view PDFs and grade or flag students. Assignment setup,
imports, document linking, reports, and pairing management are host-only.
Use a certificate trusted by your browser/device. Grader does not install
certificates or change firewall settings.

### For Developers

Requires **Go 1.26.5+**. Use Node 24 or newer for the UI tests only.

```bash
git clone https://github.com/Dectre/Grader.git
cd Grader
go mod download
go mod verify
go test -count=1 ./...
go vet ./...
node --test tests/*.test.mjs

# Build
go build -o Grader.exe          # Windows
go build -o grader              # Linux/macOS

# Cross-compile for Windows from Linux/macOS
GOOS=windows GOARCH=amd64 go build -o Grader.exe
```

Run it:
```bash
./Grader.exe   # or ./grader
```

---

## 🗃️ Input Files

Preview checks the entire UTF-8 input (8 MiB maximum) before applying it.
Cancel leaves the assignment unchanged. A validation error identifies the
first problem row. Once reports exist, use a separate assignment for changed
inputs. The previous input is retained beside the new one with a .bak suffix.
English First name, Last name and Username are also supported.

### `students.csv`
Moodle's student export format. Must have these columns (UTF-8 with or without BOM):

```csv
نام,نام خانوادگی,نام کاربری
علی,احمدی,810101234
زهرا,محمدی,810105678
```

### `rubric.csv`
Two columns: `Question,Max Grade`.

```csv
Question,Max Grade
سوال ۱,20
سوال ۲,30
سوال ۳,50
```

### PDF limits

Use PDF files of at most 32 MiB each. Each archive may contain up to 2,000
entries. The request and expanded PDF batch are each capped at 256 MiB.
Grader checks the PDF header and trailer and refuses filename collisions.
A failed batch removes its own newly written files. Check the folder if
cleanup is interrupted. Keep originals backed up separately.

### PDFs
Two ways to import:
- **Bulk zip upload** (recommended): upload the Moodle zip; the parent folder and filename are retained in each imported name.
- **Multiple PDFs**: drop several PDFs at once.

Use an exact student ID such as `0003.pdf` or a unique full name. The matcher normalizes Persian and Arabic letter variants, case and spacing. It leaves ambiguous names, conflicting identifiers and multiple candidates unassigned for review. Moodle participant numbers are separate from student IDs.

To resolve an ambiguous match, select the student, choose **Choose PDF**,
preview an imported document, and confirm the link. **Unlink PDF** records
an explicit decision and disables automatic matching for that student. A
PDF already linked to another student becomes available after unlinking it
there. Source files and grades are preserved. If the bytes of a manually
linked PDF change, preview it and confirm the link again.

The link file is stored in each assignment as `output/document-links.json`.
Keep it with the assignment backup. There is no conversion of existing
submissions. To roll back, keep this file with the backup and recheck all
associations before using a version that only supports automatic matching.

---

## 🏗️ Architecture

```text
grader/
├── main.go                          # Entry point + browser launch
├── index.html                       # Grader UI (embedded)
├── select.html                      # Assignment selector UI (embedded)
├── fonts/                           # Vazirmatn + Inter (embedded)
└── internal/
    ├── api/
    │   ├── server.go                # Gin router + auth middleware
    │   └── select_handlers.go       # Assignment CRUD + file handlers
    ├── manager/
    │   ├── manager.go               # DataManager: load/save students, grades
    │   ├── exporter.go              # Excel + CSV report builder
    │   ├── assignments.go           # Registry (assignments.json)
    │   └── pdfimport.go             # Zip extraction + PDF import
    ├── models/                      # Student struct
    └── utils/                       # String cleaning helpers
```

The `index.html`, `select.html`, and `fonts/` are **embedded** into the binary via `go:embed`, so the compiled executable is fully self-contained.

---

## Registry upgrade and recovery

Back up the entire Assignments directory before upgrading. On first read,
legacy entries receive random stable IDs and retain their original folders.
The original registry is kept as assignments.json.legacy and the previous
revision as assignments.json.bak. An interrupted upgrade resumes when the
legacy backup matches the current registry. If the primary registry is
missing and either backup exists, Grader waits for recovery. Renaming
changes the title only. New API clients select by ID. Archive hides a record
without deleting files. An assignment whose folder has been moved or removed
stays unavailable until its folder is restored.

To restore an archived assignment, stop Grader, copy the folder and registry,
remove the archived field on that ID in assignments.json, check for duplicate
titles and restart. For rollback to a previous binary restore the entire
pre-upgrade backup. Do not mix registry versions or rename folders by hand.

## PDF viewer

The grading workspace embeds [Mozilla PDF.js](https://github.com/mozilla/pdf.js)
with local assets. Use its controls for page jumps, thumbnails, single or
continuous layout, zoom, Fit Width, Fit Page, rotation and drag-to-pan.
The browser remembers position by assignment, student and document. Grader can
preload the next PDF in the current queue up to 4 MiB and cancels it when
you move to another student.
**Open in New Tab** opens an independent viewer. Password-protected and
unsupported PDFs can still be opened with **Open original**.

Grader embeds PDF.js 6.5.438 and its fonts, CMaps and decoders. See
[the bundled license](viewer/LICENSE) and the asset-specific license files
in `viewer/`. The embedded viewer does not run PDF scripts.

## Review queue

Filter grading by partial, pending, flagged, missing PDFs, or explicit
absence. Previous, Next, and Save + Next follow the selected filter in roster
order. Resume unfinished jumps to the next student with a PDF and unfinished
grades. The resolved count includes completed grading and explicit absences.

## SQLite storage migration

Existing assignments keep using their current grading files until you choose
to migrate them. Close Grader, then run these commands against the directory
that contains `Assignments`. Use the assignment's display name or stable ID.

```powershell
.\Grader.exe -data-dir "D:\Grading" -assignment "Quiz 1" -sqlite preview
.\Grader.exe -data-dir "D:\Grading" -assignment "Quiz 1" -sqlite apply
.\Grader.exe -data-dir "D:\Grading" -assignment "Quiz 1" -sqlite rollback
```

- **Preview** reads the legacy registry, roster, rubric, and saved grades.
  CSV takes precedence. An Excel-only assignment uses the supported legacy
  workbook format. Grader compares both snapshots and reports counts, sums,
  submission states and attached PDFs. Preview leaves assignment files alone.
- **Apply** creates a checksum-verified backup under `output/before-sqlite-*`
  and switches to `output/sqlite/grades.sqlite` after verification. Repeating
  the command reports the active database. Original PDFs and drafts stay in
  their own folders. Totals are recomputed from marks as in legacy Grader.
- **Rollback** exports the current SQLite roster, rubric, grades and manual
  links to legacy files, verifies a readback, and archives the SQLite folder
  in an `output/before-rollback-*` backup. The database stays active if
  verification fails. Download Excel again to refresh the workbook.

The assignment chooser and archive status still use the registry. After
migration, SQLite supplies the roster, rubric, grades and manual document
links. Use rollback before changing roster or rubric via CSV import. Back up
the entire assignment before experimenting on existing grades. The driver
is [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite), distributed
under BSD-3-Clause and usable without CGO. See [SQLite license notices](licenses/sqlite/).

### Grade one question across students

Under **Questions**, choose a question from the grading mode menu. The
selected question stays in view as you navigate the review queue. Use
**Question note** for feedback on that student's answer and **Save & next**
to save before moving to the next student. Select **All questions** to
return to the full rubric and the general student note. The Excel export
has one numbered worksheet per question, in rubric order. Each worksheet
lists every student with their name, ID, score, and saved question note.
The general student note stays in the **Description** column on **Sheet1**.

## Reviewing concurrent changes

When another tab saves the same student, Grader preserves your edits and
offers **Review changes**. The comparison combines independent edits to
scores and notes. Choose the saved or draft value for each field edited in
both tabs, then apply the result to your draft. Submit the reviewed draft
to save it. If the PDF changed, the review offers to reload the saved record
after you discard your edits in the current tab.

## Google Sheets

Open **Google Sheets**, sign in, and create a native spreadsheet in your Drive for the assignment. Grader mirrors saved grades and notes to that spreadsheet.
Grader saves locally and retries after a connection loss. See the [setup guide](docs/GOOGLE-SHEETS.md).

## Grade history

Open **Grade history** on a migrated assignment to see who changed a grade
or flag, when it changed, and the previous and current values. Use Undo or
Redo to correct one student's record. Add a reason when useful. Corrections
are recorded as new history entries and remain available after reopening.
The history view lists the latest 30 events. A changed PDF link prevents
undoing grades across that document boundary.

Launch with `-grader-name "Name"` to label changes from the host. Changes
from a paired device carry its approved device label. The history view and
corrections are available on the host. Earlier grades become the starting
state at migration. Rolling back storage archives the history with SQLite.

## Recovering unfinished grading

On the host, Grader saves a draft after a short pause and when switching
students. Committing a grade still requires **Submit**. Drafts never appear
in reports. Reopen the assignment to restore drafts that match the saved
grade and document. If either changed, compare the draft with the saved
version before restoring or discarding it. Keep the assignment's output
directory with its backups. The last student and field locks are remembered
by the browser for the same address. PDF page position and zoom depend on
the browser's PDF viewer.

## Saving and recovery

A submission is confirmed only after the CSV snapshot is replaced. Save + Next
keeps the form open on failure. If Excel is locked, the grade is still saved.
Close the workbook and click Excel to rebuild it, including any recent flags.
Flag changes update CSV immediately and appear on the next Excel export.

If the snapshot is damaged, stop Grader, copy the entire assignment to a safe
location and inspect output/grades.csv.bak. This is the previous snapshot and
may omit the most recent edit. Restore a verified copy as output/grades.csv,
keeping the original roster and rubric, and reopen to check grades. The format
is unchanged. Restore the entire backup to roll back.

### Workbook-only recovery

When neither grades.csv nor its backup exists, Grader reads the legacy
grades.xlsx layout (questions in row 1, identity headers in row 7).
It recomputes totals from marks and treats explicit absence or numeric marks,
including zero, as recorded submissions. An empty row remains pending.
A comment alone has ambiguous status. Review the original and restore a
verified CSV in that case. Opening never regenerates the source workbook.
Back up the original before saving or exporting again.

## Sample data and upgrades

Back up Assignments, PDFs, Data and output outside the checkout **before pulling**.
Git can remove previously tracked examples on update. This change only removes
them from the current tree. Older revisions still contain them. Restore your
own backup to a private working directory if needed. Never commit live data.

Use the synthetic CSVs in `testdata/` to create HW9 and HW10 in a disposable
working directory. Use identical copies of a blank PDF named 0001.pdf through
0004.pdf. Leave 0005 without a file. Run `node --test tests/privacy.test.mjs`
from a checkout to verify the sample order and Git exclusions.

## 🧪 Testing the Workflow

1. Run the app → browser opens.
2. Click **Create**, name it `HW1`.
3. Click ⚙️ → upload a zip of PDFs, or edit `rubric.csv` and `students.csv` inline.
4. Click the `HW1` item to open the grader.
5. Use `PageDown` to cycle students, `Enter` to jump between grade fields, `Ctrl+Enter` to submit.
6. Press `?` anytime to see the shortcut cheat-sheet.
7. When done, click ⬇️ **Excel** to download the final report.

---

## ⚠️ Troubleshooting

| Problem | Solution |
|---|---|
| **"Port 8080 already in use"** | Grader will choose a free port. Use the printed address. |
| **PDF not matching a student** | Ensure the PDF filename contains both the first and last name. Spaces and underscores are ignored. |
| **Excel file locked** | Close `grades.xlsx` and click Excel to regenerate it from saved grades. |
| **Theme or settings lost** | Settings are stored in `localStorage`. Clearing browser data resets them. |
| **Assignment disappeared** | Only directories with a `Data/` subfolder are auto-imported. Check `Assignments/assignments.json`. |

---

## 🤝 Contributing

Pull requests are welcome! For major changes, please open an issue first.

```bash
# Create a feature branch
git checkout -b feature/my-thing

# Keep commits focused
git commit -m "feat(ui): my new feature"

# Push and open a PR
git push origin feature/my-thing
```

Commit message conventions: `feat:`, `fix:`, `refactor:`, `style:`, `docs:`.

---

## 📜 License

This project is open source. See [LICENSE](LICENSE) for details.

---

<div align="center">

**⭐ If you found this repository helpful, please give it a star!**

</div>
