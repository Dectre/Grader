package api

import (
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"grader/internal/manager"
	"grader/internal/models"
	"grader/internal/sheets"

	"github.com/gin-gonic/gin"
)

type Server struct {
	router    *gin.Engine
	sessions  map[string]*gradingSession
	staticFS  embed.FS
	mu        sync.Mutex
	sheetSync *sheets.Sync
	sheetAuth sheetAuth
}

func NewServer(staticFS embed.FS) *Server {
	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()
	s := &Server{router: r, staticFS: staticFS, sessions: make(map[string]*gradingSession)}
	r.Use(func(c *gin.Context) {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.Next()
	})
	s.setupRoutes()
	return s
}

func (s *Server) setupRoutes() {
	s.router.GET("/", s.handleHome)

	subFS, err := fs.Sub(s.staticFS, "fonts")
	if err == nil {
		s.router.StaticFS("/fonts", http.FS(subFS))
	}

	if viewFS, err := fs.Sub(s.staticFS, "viewer"); err == nil {
		s.router.StaticFS("/viewer", http.FS(viewFS))
	}

	s.router.GET("/api/assignments", s.handleListAssignments)
	s.router.POST("/api/assignments", s.handleCreateAssignment)
	s.router.POST("/api/select", s.handleSelectAssignment)

	s.router.GET("/api/assignment/:name/files/:kind", s.handleGetDataFile)
	s.router.POST("/api/assignment/:name/files/:kind", s.handleUploadDataFile)
	s.router.POST("/api/assignment/:name/files/:kind/text", s.handleSetDataText)
	s.router.POST("/api/assignment/:name/pdfs", s.handleUploadPDFs)
	s.router.POST("/api/assignment/:name/delete", s.handleDeleteAssignment)
	s.router.POST("/api/assignment/:name/rename", s.handleRenameAssignment)

	grading := s.router.Group("/api/v1/assignments/:assignment")
	grading.GET("/sheets", s.handleSheetStatus)
	grading.POST("/sheets", s.handleSheetSettings)
	grading.POST("/sheets/login", s.handleSheetLogin)
	grading.POST("/sheets/logout", s.handleSheetLogout)
	grading.GET("/init", s.scoped((*gradingSession).handleInit))
	grading.GET("/student/:id", s.scoped((*gradingSession).handleGetStudent))
	grading.POST("/student/:id/draft", s.scoped((*gradingSession).handleDraft))
	grading.GET("/student/:id/history", s.scoped((*gradingSession).handleHistory))
	grading.POST("/student/:id/history", s.afterSheetWrite(s.scoped((*gradingSession).handleHistoryAction)))
	grading.POST("/student/:id/submit", s.afterSheetWrite(s.scoped((*gradingSession).handleSubmit)))
	grading.POST("/student/:id/flag", s.afterSheetWrite(s.scoped((*gradingSession).handleFlag)))
	grading.POST("/student/:id/upload", s.scoped((*gradingSession).handleUpload))
	grading.GET("/student/:id/documents", s.scoped((*gradingSession).handleDocumentOptions))
	grading.GET("/student/:id/document-preview", s.scoped((*gradingSession).handleDocumentPreview))
	grading.POST("/student/:id/document", s.scoped((*gradingSession).handleDocumentChoice))
	grading.GET("/pdf/:id", s.scoped((*gradingSession).handleGetPDF))
	grading.GET("/download/grades", s.scoped((*gradingSession).handleDownloadGrades))
	grading.GET("/download/pdf_view", s.scoped((*gradingSession).handlePDFView))
}

type gradingSession struct {
	dm        *manager.DataManager
	revisions map[string]string
}

func newSession(dm *manager.DataManager) *gradingSession {
	session := &gradingSession{dm: dm, revisions: make(map[string]string)}
	for _, st := range dm.Students {
		session.revisions[st.ID] = rand.Text()
	}
	return session
}

func (s *Server) scoped(handler func(*gradingSession, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		session := s.sessions[c.Param("assignment")]
		if session == nil {
			c.JSON(409, gin.H{"error": "Assignment changed. Reopen it before grading."})
			return
		}
		item, ok := resolve(c, c.Param("assignment"))
		if !ok {
			return
		}
		if item.Path() != session.dm.AssignmentDir {
			c.JSON(409, gin.H{"error": "Assignment changed"})
			return
		}
		if id := c.Param("id"); id != "" && c.Request.Method == http.MethodPost {
			rev, ok := session.revisions[id]
			if !ok {
				c.JSON(404, gin.H{"error": "Unknown student"})
				return
			}
			if c.GetHeader("If-Match") != rev {
				c.JSON(409, gin.H{"code": "record_changed", "error": "Record changed. Review the saved grades before retrying."})
				return
			}
		}
		handler(session, c)
	}
}

func (s *gradingSession) advance(c *gin.Context, id string) {
	s.revisions[id] = rand.Text()
	c.Header("ETag", s.revisions[id])
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

func (s *gradingSession) findStudent(id string) *models.Student {
	return s.dm.StudentByID(id)
}

func (s *gradingSession) handleInit(c *gin.Context) {
	var students []map[string]interface{}
	for _, st := range s.dm.Students {
		students = append(students, map[string]interface{}{
			"index":         st.Index,
			"id":            st.ID,
			"name":          st.Name,
			"surname":       st.Surname,
			"has_pdf":       st.HasPDF,
			"is_submitted":  st.IsSubmitted,
			"not_submitted": st.NotSubmitted,
			"fully_graded":  st.FullyGraded,
			"flagged":       st.Flagged,
		})
	}
	c.JSON(200, gin.H{
		"questions":  s.dm.Questions,
		"max_grades": s.dm.MaxGrades,
		"students":   students,
		"stats":      s.dm.GetStats(),
	})
}

func (s *gradingSession) handleGetStudent(c *gin.Context) {
	id := c.Param("id")
	st := s.findStudent(id)
	if st == nil {
		c.JSON(404, gin.H{"error": "Not Found"})
		return
	}
	draft, draftErr := s.readDraft(st)
	data := gin.H{
		"draft": draft, "draft_base": s.draftBase(st),
		"grades": st.Grades, "revision": s.revisions[id],
		"document_revision": snapshotDigest(s.documentSnapshot(st)),
		"has_pdf":           st.HasPDF,
		"history_available": s.dm.HasGradeHistory(),
		"description":       st.Description,
		"question_notes":    st.QuestionNotes,
		"not_submitted":     st.NotSubmitted,
		"is_submitted":      st.IsSubmitted,
		"fully_graded":      st.FullyGraded,
		"flagged":           st.Flagged,
	}
	if draftErr != nil {
		data["draft_error"] = "Could not read the previous draft."
	}
	c.JSON(200, data)
}

func (s *gradingSession) handleSubmit(c *gin.Context) {
	id := c.Param("id")
	student := s.findStudent(id)
	if student == nil {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	var body struct {
		Grades           map[string]any    `json:"grades"`
		QuestionNotes    map[string]string `json:"question_notes"`
		Comments         *string           `json:"comments"`
		NotSubmitted     *bool             `json:"not_submitted"`
		DocumentRevision string            `json:"document_revision"`
		Reason           string            `json:"reason"`
	}
	if !decodeChange(c, &body) {
		return
	}
	if body.DocumentRevision != "" && body.DocumentRevision != snapshotDigest(s.documentSnapshot(student)) {
		c.JSON(409, gin.H{"code": "document_changed", "error": "The PDF changed while you were grading."})
		return
	}
	if len(body.Reason) > 500 {
		c.JSON(422, gin.H{"error": "Keep the reason within 500 bytes."})
		return
	}
	if body.Grades == nil {
		c.JSON(422, gin.H{"error": "Expected a grades object"})
		return
	}
	absent := student.NotSubmitted
	if body.NotSubmitted != nil {
		absent = *body.NotSubmitted
	}
	limits := make(map[string]float64, len(s.dm.Questions))
	for i, q := range s.dm.Questions {
		limits[q] = s.dm.MaxGrades[i]
	}
	for q, v := range body.Grades {
		limit, known := limits[q]
		if !known {
			c.JSON(422, gin.H{"error": "Unknown question: " + q})
			return
		}
		if v == "" {
			continue
		}
		grade, ok := v.(float64)
		if !ok || math.IsNaN(grade) || math.IsInf(grade, 0) || grade < 0 || grade > limit || absent {
			c.JSON(422, gin.H{"error": fmt.Sprintf("Invalid grade for %s. Use a number from 0 to %g, or leave blank for absence.", q, limit)})
			return
		}
	}
	if err := manager.ValidateQuestionNotes(student, body.QuestionNotes); err != nil {
		c.JSON(422, gin.H{"error": err.Error()})
		return
	}
	if choice, manual := s.dm.DocumentChoice(id); manual && choice.Name != "" && !absent {
		if _, version, _, err := s.dm.ReadPDF(choice.Name); err != nil || version != choice.Version {
			c.JSON(409, gin.H{"error": "Linked PDF changed. Choose and preview the document again."})
			return
		}
	}
	if err := s.dm.SaveGradeWithNotes(id, body.Grades, body.Comments, body.QuestionNotes, body.NotSubmitted, auditActor(c, body.Reason, "Submitted grades")); err != nil {
		if rejectRecordConflict(c, err) {
			return
		}
		c.JSON(500, gin.H{"error": "Could not save grades. Check output folder and retry."})
		return
	}
	s.advance(c, id)
	s.dm.Touch()
	result := gin.H{"status": "success", "stats": s.dm.GetStats(), "draft_base": s.draftBase(s.findStudent(id))}
	if err := s.dm.WriteExcelReport(); err != nil {
		result["report_error"] = "Grades saved. Close the workbook and click Excel to retry."
	}
	c.JSON(200, result)
}

func rejectRecordConflict(c *gin.Context, err error) bool {
	if !errors.Is(err, manager.ErrRecordConflict) {
		return false
	}
	c.JSON(409, gin.H{"error": "Record changed in storage. Restart Grader to refresh this assignment before editing again."})
	return true
}

func decodeChange(c *gin.Context, dst any) bool {
	reader := http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		c.JSON(400, gin.H{"error": "Expected one valid JSON object up to 1 MiB"})
		return false
	}
	return true
}

func (s *gradingSession) handleFlag(c *gin.Context) {
	id := c.Param("id")
	if s.findStudent(id) == nil {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	var body struct {
		Flagged *bool `json:"flagged"`
	}
	if !decodeChange(c, &body) {
		return
	}
	if body.Flagged == nil {
		c.JSON(422, gin.H{"error": "Expected true or false for flagged"})
		return
	}
	if err := s.dm.SetFlagAs(id, *body.Flagged, auditActor(c, "", "Changed review flag")); err != nil {
		if rejectRecordConflict(c, err) {
			return
		}
		c.JSON(500, gin.H{"error": "Could not save flag."})
		return
	}
	s.advance(c, id)
	s.dm.Touch()
	c.JSON(200, gin.H{"status": "success"})
}

func (s *gradingSession) handleUpload(c *gin.Context) {
	id := c.Param("id")
	student := s.findStudent(id)
	if student == nil {
		c.JSON(404, gin.H{"error": "Not Found"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 33<<20)
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(400, gin.H{"error": "Choose a PDF up to 32 MiB"})
		return
	}
	defer file.Close()
	if err := s.dm.UploadDocument(id, file); err != nil {
		if rejectRecordConflict(c, err) {
			return
		}
		c.JSON(422, gin.H{"error": "Could not import and link PDF. Check the file and output folder."})
		return
	}
	s.advance(c, id)
	s.dm.Touch()
	c.JSON(200, gin.H{"status": "success"})
}

func (s *gradingSession) handleGetPDF(c *gin.Context) {
	id := c.Param("id")
	st := s.findStudent(id)
	if st == nil || !st.HasPDF {
		c.JSON(404, gin.H{"error": "Not Found"})
		return
	}
	if revision := c.Query("revision"); revision != "" && revision != s.revisions[id] {
		c.JSON(409, gin.H{"error": "Document selection changed. Reselect the student."})
		return
	}
	name := filepath.Base(st.PDFPath)
	if choice, manual := s.dm.DocumentChoice(id); manual {
		data, version, modified, err := s.dm.ReadPDF(name)
		if err != nil || version != choice.Version {
			c.JSON(409, gin.H{"error": "Linked PDF changed. Preview it again before grading."})
			return
		}
		writeInlinePDF(c, name, data, modified)
		return
	}
	c.Header("Content-Disposition", "inline")
	c.Header("Cache-Control", "no-store")
	c.File(st.PDFPath)
}

func (s *gradingSession) handleDownloadGrades(c *gin.Context) {
	if err := s.dm.WriteExcelReport(); err != nil {
		c.String(500, "Could not rebuild grades.xlsx. Close the workbook and retry.")
		return
	}
	c.Header("Content-Disposition", "attachment; filename=grades.xlsx")
	c.Header("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.File(s.dm.ExcelPath)
}

func (s *gradingSession) handlePDFView(c *gin.Context) {
	html := s.buildHTMLHead()
	html += s.renderStatRows()
	html += s.renderStudentRows()
	c.Data(200, "text/html; charset=utf-8", []byte(html))
}

func (s *gradingSession) buildHTMLHead() string {
	return `<!DOCTYPE html><html lang="fa" dir="rtl"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0"><title>Grades Report</title><style>@font-face { font-family: 'Vazirmatn'; src: url('/fonts/Vazirmatn.ttf'); }body { font-family: 'Vazirmatn', Tahoma, Arial, sans-serif; padding: 20px; background: #fff; color: #000; direction: rtl; }h2 { text-align: center; color: #333; margin-bottom: 20px; }.table { width: 100%; border-collapse: collapse; font-size: 13px; text-align: center; border: 2px solid #000; }.table th, .table td { border: 1px solid #000; padding: 6px; vertical-align: middle; }.table th { background-color: #f4f4f4; color: #000; font-weight: bold; }.stat-row th { text-align: left; padding-left: 15px; border-bottom: 1px solid #000; }.header-row th { border-top: 2px solid #000; border-bottom: 2px solid #000; }.desc-col { text-align: right; max-width: 400px; line-height: 1.6; }.flagged-cell { background-color: #FFFF00; }.table tbody tr:last-child td { border-bottom: 2px solid #000; }@media print {body { padding: 0; }.no-print { display: none; }}</style></head><body><div class="no-print" style="text-align: center; margin-bottom: 20px;"><button onclick="window.print()" style="padding: 10px 20px; font-size: 16px; cursor: pointer; background: #1f6feb; color: white; border: none; border-radius: 5px; font-family: 'Vazirmatn';">Print / Save as PDF</button></div><h2>گزارش نمرات دانشجویان</h2><table class="table"><thead>`
}

func (s *gradingSession) renderStatRows() string {
	statsData := s.dm.GetStats()["data"].(map[string]interface{})
	html := s.renderGradedCountRow(statsData)
	html += s.renderStatLabelRows(statsData)
	html += "<tr class='header-row'><th>First Name</th><th>Last Name</th><th>Student ID</th>"
	for _, q := range s.dm.Questions {
		html += fmt.Sprintf("<th>%s</th>", template.HTMLEscapeString(q))
	}
	html += "<th>Total Score</th><th>Description</th><th>Not Submitted</th><th>Fully Graded</th><th>Flagged</th></tr></thead><tbody>"
	return html
}

func (s *gradingSession) renderGradedCountRow(statsData map[string]interface{}) string {
	html := "<tr class='stat-row'><th colspan='3'>Graded Count</th>"
	for _, q := range s.dm.Questions {
		val := statsData[q].(map[string]float64)["count"]
		html += fmt.Sprintf("<td>%.0f</td>", val)
	}
	val := statsData["Total Score"].(map[string]float64)["count"]
	html += fmt.Sprintf("<td>%.0f</td><td></td><td></td><td></td><td></td></tr>", val)
	return html
}

func (s *gradingSession) renderStatLabelRows(statsData map[string]interface{}) string {
	html := ""
	labels := []string{"Mean", "Median", "Max", "Min"}
	keys := []string{"avg", "med", "max", "min"}
	for i, label := range labels {
		html += fmt.Sprintf("<tr class='stat-row'><th colspan='3'>%s</th>", label)
		for _, q := range s.dm.Questions {
			val := statsData[q].(map[string]float64)[keys[i]]
			html += fmt.Sprintf("<td>%.2f</td>", val)
		}
		val := statsData["Total Score"].(map[string]float64)[keys[i]]
		html += fmt.Sprintf("<td>%.2f</td><td></td><td></td><td></td><td></td></tr>", val)
	}
	return html
}

func (s *gradingSession) renderStudentRows() string {
	html := ""
	for _, st := range s.dm.Students {
		html += s.renderStudentRow(st)
	}
	html += "</tbody></table></body></html>"
	return html
}

func (s *gradingSession) renderStudentRow(st *models.Student) string {
	html := "<tr>"
	flagClass := ""
	if st.Flagged {
		flagClass = " class='flagged-cell'"
	}
	html += fmt.Sprintf("<td%s>%s</td><td%s>%s</td><td%s>%s</td>", flagClass, template.HTMLEscapeString(st.Name), flagClass, template.HTMLEscapeString(st.Surname), flagClass, template.HTMLEscapeString(st.ID))
	for _, q := range s.dm.Questions {
		if st.NotSubmitted {
			html += "<td></td>"
		} else if val, ok := st.Grades[q].(float64); ok {
			html += fmt.Sprintf("<td>%.2f</td>", val)
		} else {
			html += "<td></td>"
		}
	}
	if st.NotSubmitted {
		html += "<td>0.00</td>"
	} else if st.FullyGraded {
		html += fmt.Sprintf("<td>%.2f</td>", st.TotalScore)
	} else {
		html += "<td></td>"
	}
	desc := strings.ReplaceAll(template.HTMLEscapeString(st.Description), "\n", "<br>")
	desc = strings.ReplaceAll(desc, "\\n", "<br>")
	html += fmt.Sprintf("<td class='desc-col'>%s</td>", desc)
	if st.NotSubmitted {
		html += "<td>☑</td>"
	} else {
		html += "<td>☐</td>"
	}
	if st.FullyGraded {
		html += "<td>☑</td>"
	} else {
		html += "<td>☐</td>"
	}
	if st.Flagged {
		html += "<td>☑</td>"
	} else {
		html += "<td>☐</td>"
	}
	html += "</tr>"
	return html
}
