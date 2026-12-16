package api

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"grader/internal/manager"
)

func (s *gradingSession) handleDocumentOptions(c *gin.Context) {
	id := c.Param("id")
	if s.findStudent(id) == nil {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	options, err := s.dm.DocumentOptions(id)
	if err != nil {
		c.JSON(500, gin.H{"error": "Could not read the PDF folder."})
		return
	}
	c.JSON(200, gin.H{"documents": options, "revision": s.revisions[id]})
}

func (s *gradingSession) handleDocumentPreview(c *gin.Context) {
	id := c.Param("id")
	if s.findStudent(id) == nil {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	name := c.Query("name")
	data, version, modified, err := s.dm.PreviewDocument(id, name)
	if err != nil {
		documentError(c, err)
		return
	}
	c.Header("X-Document-Version", version)
	writeInlinePDF(c, name, data, modified)
}

func (s *gradingSession) handleDocumentChoice(c *gin.Context) {
	var body struct {
		Name    *string `json:"name"`
		Version string  `json:"version"`
	}
	if !decodeChange(c, &body) {
		return
	}
	if body.Name == nil {
		c.JSON(422, gin.H{"error": "Choose a PDF or explicitly clear the link."})
		return
	}
	id := c.Param("id")
	if err := s.dm.ChangeDocument(id, manager.DocumentChoice{Name: *body.Name, Version: body.Version}); err != nil {
		documentError(c, err)
		return
	}
	s.advance(c, id)
	c.JSON(200, gin.H{"has_pdf": s.findStudent(id).HasPDF})
}

func documentError(c *gin.Context, err error) {
	if rejectRecordConflict(c, err) {
		return
	}
	if errors.Is(err, manager.ErrDocumentAssigned) || errors.Is(err, manager.ErrDocumentChanged) {
		c.JSON(409, gin.H{"error": err.Error()})
		return
	}
	c.JSON(500, gin.H{"error": "Could not read or save the document link."})
}

func writeInlinePDF(c *gin.Context, name string, data []byte, modified time.Time) {
	c.Header("Content-Type", "application/pdf")
	c.Header("Content-Disposition", "inline")
	c.Header("Cache-Control", "no-store")
	http.ServeContent(c.Writer, c.Request, name, modified, bytes.NewReader(data))
}
