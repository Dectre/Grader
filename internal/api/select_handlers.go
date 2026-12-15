package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"grader/internal/manager"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleHome(c *gin.Context) {
	name := "index.html"
	if s.sessions[c.Query("assignment")] == nil {
		name = "select.html"
	}
	file, err := s.staticFS.ReadFile(name)
	if err != nil {
		c.String(500, "Error loading "+name)
		return
	}
	c.Data(200, "text/html; charset=utf-8", file)
}

func (s *Server) handleListAssignments(c *gin.Context) {
	items, err := manager.GetAssignments()
	if err != nil {
		c.JSON(409, gin.H{"error": "Cannot read assignment registry. Check assignments.json and backups."})
		return
	}
	c.JSON(200, gin.H{"assignments": items})
}

func (s *Server) handleCreateAssignment(c *gin.Context) {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.BindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	item, err := manager.CreateAssignment(name)
	if err != nil {
		c.JSON(409, gin.H{"error": "Invalid or duplicate assignment, or directory unavailable."})
		return
	}
	c.JSON(200, gin.H{"status": "success", "id": item.ID})
}

func resolve(c *gin.Context, id string) (manager.Assignment, bool) {
	item, err := manager.ResolveAssignment(id)
	if err != nil {
		c.JSON(404, gin.H{"error": "Assignment unavailable"})
		return item, false
	}
	return item, true
}

func (s *Server) handleSelectAssignment(c *gin.Context) {
	var body struct {
		ID string `json:"id"`
	}
	if err := c.BindJSON(&body); err != nil || body.ID == "" {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	item, ok := resolve(c, body.ID)
	if !ok {
		return
	}
	if s.sessions[body.ID] != nil {
		c.JSON(200, gin.H{"status": "ok"})
		return
	}
	dm, needsSetup := manager.NewDataManager(item.Path())
	if needsSetup {
		c.JSON(200, gin.H{
			"status":   "needs_setup",
			"data_dir": filepath.Join(item.Path(), "Data"),
		})
		return
	}
	if dm == nil {
		c.JSON(409, gin.H{"error": "Cannot read saved grades. Check roster, rubric and backup before continuing."})
		return
	}
	s.sessions[body.ID] = newSession(dm)
	dm.Touch()
	c.JSON(200, gin.H{"status": "ok"})
}

func dataFileName(kind string) (string, bool) {
	switch kind {
	case "rubric":
		return "rubric.csv", true
	case "students":
		return "students.csv", true
	}
	return "", false
}

func (s *Server) handleGetDataFile(c *gin.Context) {
	item, valid := resolve(c, c.Param("name"))
	if !valid {
		return
	}
	fname, ok := dataFileName(c.Param("kind"))
	if !ok {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	data, err := os.ReadFile(filepath.Join(item.Path(), "Data", fname))
	if err != nil {
		c.JSON(200, gin.H{"content": ""})
		return
	}
	c.JSON(200, gin.H{"content": string(data)})
}

func (s *Server) handleUploadDataFile(c *gin.Context) {
	item, valid := resolve(c, c.Param("name"))
	if !valid {
		return
	}
	fname, ok := dataFileName(c.Param("kind"))
	if !ok {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	file, err := c.FormFile("file")
	if err != nil || file == nil {
		c.JSON(400, gin.H{"error": "No file"})
		return
	}
	dataDir := filepath.Join(item.Path(), "Data")
	os.MkdirAll(dataDir, 0755)
	if err := c.SaveUploadedFile(file, filepath.Join(dataDir, fname)); err != nil {
		c.JSON(500, gin.H{"error": "Save failed"})
		return
	}
	delete(s.sessions, c.Param("name"))
	c.JSON(200, gin.H{"status": "success"})
}

func (s *Server) handleSetDataText(c *gin.Context) {
	item, valid := resolve(c, c.Param("name"))
	if !valid {
		return
	}
	fname, ok := dataFileName(c.Param("kind"))
	if !ok {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := c.BindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	dataDir := filepath.Join(item.Path(), "Data")
	os.MkdirAll(dataDir, 0755)
	if err := os.WriteFile(filepath.Join(dataDir, fname), []byte(body.Content), 0644); err != nil {
		c.JSON(500, gin.H{"error": "Write failed"})
		return
	}
	delete(s.sessions, c.Param("name"))
	c.JSON(200, gin.H{"status": "success"})
}

func (s *Server) handleUploadPDFs(c *gin.Context) {
	item, valid := resolve(c, c.Param("name"))
	if !valid {
		return
	}
	pdfDir := filepath.Join(item.Path(), "PDFs")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<20)
	form, err := c.MultipartForm()
	if err != nil || len(form.File["files"]) == 0 {
		c.JSON(400, gin.H{"error": "Choose a PDF or ZIP batch up to 256 MiB"})
		return
	}
	batch := manager.NewPDFBatch(pdfDir)
	for _, fh := range form.File["files"] {
		src, err := fh.Open()
		if err == nil {
			if strings.EqualFold(filepath.Ext(fh.Filename), ".zip") {
				err = batch.AddZip(src, fh.Size)
			} else {
				err = batch.Add(fh.Filename, src)
			}
			if closeErr := src.Close(); err == nil {
				err = closeErr
			}
		}
		if err != nil {
			if batch.Rollback() != nil {
				c.JSON(500, gin.H{"error": "Import interrupted. Inspect PDFs before retrying."})
				return
			}
			c.JSON(422, gin.H{"error": "Batch rejected. Check file types, sizes and duplicate names."})
			return
		}
	}
	if batch.Count() == 0 {
		c.JSON(422, gin.H{"error": "No PDFs in archive"})
		return
	}
	delete(s.sessions, item.ID)
	c.JSON(200, gin.H{"status": "success", "added": batch.Count()})
}

func (s *Server) handleDeleteAssignment(c *gin.Context) {
	item, valid := resolve(c, c.Param("name"))
	if !valid {
		return
	}
	if err := manager.DeleteAssignment(item.ID); err != nil {
		c.JSON(500, gin.H{"error": "Delete failed"})
		return
	}
	delete(s.sessions, c.Param("name"))
	c.JSON(200, gin.H{"status": "success"})
}

func (s *Server) handleRenameAssignment(c *gin.Context) {
	oldName := c.Param("name")
	var body struct {
		Name string `json:"name"`
	}
	if err := c.BindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	newName := strings.TrimSpace(body.Name)
	if newName == "" {
		c.JSON(400, gin.H{"error": "Bad Request"})
		return
	}
	if err := manager.RenameAssignment(oldName, newName); err != nil {
		c.JSON(409, gin.H{"error": "duplicate"})
		return
	}

	c.JSON(200, gin.H{"status": "success"})
}
