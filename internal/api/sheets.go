package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"grader/internal/manager"
	"grader/internal/sheets"
)

func (s *Server) StartSheets(ctx context.Context, keyPath string) {
	var publisher sheets.Publisher
	account := ""
	problem := "Start Grader with -sheets-key to connect Google Sheets."
	if keyPath != "" {
		client, err := sheets.LoadClient(ctx, keyPath)
		if err == nil {
			publisher, account, problem = client, client.Account(), ""
		} else {
			problem = err.Error()
		}
	}
	s.sheetSync = sheets.Open("google-sheets-sync.json", publisher, account, problem)
	go s.sheetSync.Run(ctx, s.sheetSnapshot)
}

func (s *Server) sheetSnapshot(id string) ([][]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := manager.ResolveAssignment(id)
	if err != nil {
		return nil, errors.New("The assignment is unavailable. Restore it before syncing.")
	}
	var dm *manager.DataManager
	if session := s.sessions[id]; session != nil && session.dm.AssignmentDir == item.Path() {
		dm = session.dm
	} else {
		dm, _ = manager.NewDataManager(item.Path())
	}
	if dm == nil {
		return nil, errors.New("Could not read the assignment grades. Grader will retry.")
	}
	return dm.SheetsRows(), nil
}

func (s *Server) afterSheetWrite(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		next(c)
		if s.sheetSync != nil && c.Writer.Status() == http.StatusOK {
			s.sheetSync.Request(c.Param("assignment"), false)
		}
	}
}

func (s *Server) sheetSettingsAvailable(c *gin.Context) (string, bool) {
	if c.Request.TLS != nil || s.sheetSync == nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Google Sheets settings are available on the Grader host."})
		return "", false
	}
	id := c.Param("assignment")
	if _, ok := resolve(c, id); !ok {
		return "", false
	}
	c.Header("Cache-Control", "no-store")
	return id, true
}

func (s *Server) handleSheetStatus(c *gin.Context) {
	if id, ok := s.sheetSettingsAvailable(c); ok {
		c.JSON(http.StatusOK, s.sheetSync.Status(id))
	}
}

func (s *Server) handleSheetSettings(c *gin.Context) {
	id, ok := s.sheetSettingsAvailable(c)
	if !ok {
		return
	}
	var input struct {
		Action      string `json:"action"`
		Spreadsheet string `json:"spreadsheet"`
		Confirm     bool   `json:"confirm"`
	}
	if !decodeChange(c, &input) {
		return
	}
	var err error
	switch input.Action {
	case "connect":
		if !input.Confirm {
			err = errors.New("Confirm that saved grades may be sent to this spreadsheet.")
		} else {
			err = s.sheetSync.Connect(id, input.Spreadsheet)
		}
	case "pause":
		err = s.sheetSync.Pause(id)
	case "sync":
		status := s.sheetSync.Status(id)
		if !status.Enabled || !status.Available {
			err = errors.New("Connect a spreadsheet before syncing.")
		} else {
			s.sheetSync.Request(id, true)
		}
	default:
		err = errors.New("Choose Connect, Pause, or Sync now.")
	}
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, s.sheetSync.Status(id))
}
