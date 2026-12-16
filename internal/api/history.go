package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"grader/internal/manager"

	"github.com/gin-gonic/gin"
)

type historyActorKey struct{}

// WithHistoryActor labels a request at the server's trusted connection
// boundary. The request body cannot override this label.
func WithHistoryActor(r *http.Request, name string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), historyActorKey{}, name))
}

func auditActor(c *gin.Context, reason, fallback string) manager.AuditActor {
	name, _ := c.Request.Context().Value(historyActorKey{}).(string)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = fallback
	}
	return manager.AuditActor{Name: name, Reason: reason}
}

func (s *gradingSession) handleHistory(c *gin.Context) {
	history, err := s.dm.GradeHistory(c.Param("id"))
	if err != nil {
		handleHistoryError(c, err)
		return
	}
	c.JSON(200, history)
}

func (s *gradingSession) handleHistoryAction(c *gin.Context) {
	var body struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if !decodeChange(c, &body) {
		return
	}
	if (body.Action != "undo" && body.Action != "redo") || len(body.Reason) > 500 {
		c.JSON(422, gin.H{"error": "Choose Undo or Redo and keep the reason within 500 bytes."})
		return
	}
	id := c.Param("id")
	if err := s.dm.ReplayGradeChange(id, body.Action, auditActor(c, body.Reason, "History correction")); err != nil {
		handleHistoryError(c, err)
		return
	}
	s.advance(c, id)
	s.dm.Touch()
	c.JSON(200, gin.H{"status": "success", "stats": s.dm.GetStats()})
}

func handleHistoryError(c *gin.Context, err error) {
	if errors.Is(err, os.ErrNotExist) {
		c.JSON(404, gin.H{"error": "Unknown student"})
		return
	}
	if rejectRecordConflict(c, err) {
		return
	}
	if errors.Is(err, manager.ErrHistoryUnavailable) || errors.Is(err, manager.ErrHistoryEmpty) {
		c.JSON(409, gin.H{"error": err.Error()})
		return
	}
	c.JSON(500, gin.H{"error": "Could not read or update grade history."})
}
