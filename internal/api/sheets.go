package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"grader/internal/manager"
	"grader/internal/sheets"
)

type sheetAttempt struct{ cancel context.CancelFunc }

type sheetAuth struct {
	ctx      context.Context
	worker   context.CancelFunc
	oauth    *sheets.OAuth
	attempt  *sheetAttempt
	signedIn bool
	problem  string
}

type sheetPanelStatus struct {
	sheets.Status
	CanLogin     bool   `json:"can_login"`
	SigningIn    bool   `json:"signing_in"`
	SignedIn     bool   `json:"signed_in"`
	LoginProblem string `json:"login_problem,omitempty"`
}

func (s *Server) StartSheets(ctx context.Context, keyPath, oauthPath string) {
	s.sheetAuth.ctx = ctx
	if keyPath != "" {
		client, err := sheets.LoadClient(ctx, keyPath)
		if err == nil {
			s.setSheetWorker("google-sheets-sync.json", client, client.Account(), "")
		} else {
			s.setSheetWorker("google-sheets-sync.json", nil, "", err.Error())
		}
		return
	}

	auth, err := sheets.LoadOAuth(oauthPath)
	if err != nil {
		s.setSheetWorker("google-sheets-sync.json", nil, "", err.Error())
		return
	}
	s.sheetAuth.oauth = auth
	login, err := auth.Restore()
	if err != nil {
		s.sheetAuth.problem = err.Error()
	}
	if login.Subject == "" {
		s.setSheetWorker("google-sheets-sync.json", nil, "", "")
	} else {
		s.activateSheetLogin(login)
	}
}

func (s *Server) setSheetWorker(path string, client sheets.Publisher, account, problem string) {
	if s.sheetAuth.worker != nil {
		s.sheetAuth.worker()
	}
	ctx, cancel := context.WithCancel(s.sheetAuth.ctx)
	s.sheetAuth.worker = cancel
	worker := sheets.Open(path, client, account, problem)
	s.sheetSync = worker
	go worker.Run(ctx, s.sheetSnapshot)
}

func (s *Server) activateSheetLogin(login sheets.Login) {
	s.sheetAuth.signedIn = true
	s.setSheetWorker(login.SettingsPath(), s.sheetAuth.oauth.Client(s.sheetAuth.ctx, login), login.Email, "")
}

func (s *Server) sheetPanel(id string) sheetPanelStatus {
	return sheetPanelStatus{
		Status: s.sheetSync.Status(id), CanLogin: s.sheetAuth.oauth != nil,
		SigningIn: s.sheetAuth.attempt != nil, SignedIn: s.sheetAuth.signedIn, LoginProblem: s.sheetAuth.problem,
	}
}

func (s *Server) handleSheetLogin(c *gin.Context) {
	if _, ok := s.sheetSettingsAvailable(c); !ok {
		return
	}
	auth := &s.sheetAuth
	if auth.oauth == nil {
		c.String(http.StatusConflict, "This Grader build has no Desktop OAuth client configured.")
		return
	}
	if auth.attempt != nil {
		auth.attempt.cancel()
		auth.attempt = nil
	}
	ctx, cancel := context.WithTimeout(auth.ctx, 5*time.Minute)
	url, finish, err := auth.oauth.Begin(ctx)
	if err != nil {
		cancel()
		auth.problem = err.Error()
		c.String(http.StatusBadGateway, err.Error())
		return
	}
	attempt := &sheetAttempt{cancel: cancel}
	auth.attempt = attempt
	auth.problem = ""
	go func() {
		defer cancel()
		login, err := finish()
		s.mu.Lock()
		defer s.mu.Unlock()
		if auth.attempt != attempt {
			return
		}
		auth.attempt = nil
		if err != nil {
			auth.problem = err.Error()
			return
		}
		if err := login.Save(); err != nil {
			auth.problem = "Could not save your Google sign-in on this computer."
			return
		}
		s.activateSheetLogin(login)
	}()
	c.Redirect(http.StatusSeeOther, url)
}

func (s *Server) handleSheetLogout(c *gin.Context) {
	id, ok := s.sheetSettingsAvailable(c)
	if !ok {
		return
	}
	if s.sheetAuth.oauth == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "No Google browser sign-in to disconnect."})
		return
	}
	if err := sheets.ForgetLogin(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not remove the saved Google sign-in."})
		return
	}
	if s.sheetAuth.attempt != nil {
		s.sheetAuth.attempt.cancel()
		s.sheetAuth.attempt = nil
	}
	s.sheetAuth.signedIn = false
	s.sheetAuth.problem = ""
	s.setSheetWorker("google-sheets-sync.json", nil, "", "")
	c.JSON(http.StatusOK, s.sheetPanel(id))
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
		c.JSON(http.StatusOK, s.sheetPanel(id))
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
	case "create":
		if !s.sheetAuth.signedIn {
			err = errors.New("Sign in to your Google account to create a spreadsheet.")
		} else if !input.Confirm {
			err = errors.New("Confirm sending saved grades to your Google Drive.")
		} else {
			var assignment manager.Assignment
			assignment, err = manager.ResolveAssignment(id)
			if err == nil {
				err = s.sheetSync.Create(id, "Grader - "+assignment.Name)
			}
		}
	case "retry_creation":
		if !input.Confirm {
			err = errors.New("Confirm that you checked Google Drive before retrying creation.")
		} else {
			err = s.sheetSync.RetryCreation(id)
		}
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
		err = errors.New("Choose Create, Connect, Pause, or Sync now.")
	}
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, s.sheetPanel(id))
}
