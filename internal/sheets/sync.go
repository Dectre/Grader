package sheets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"sync"
	"time"
)

const retryDelay = 20 * time.Second

type Publisher interface {
	Publish(context.Context, Destination, [][]any) error
}

type Creator interface {
	FindSpreadsheet(context.Context, string) (string, error)
	CreateSpreadsheet(context.Context, string, string) (string, error)
}

type Link struct {
	CreateTitle     string      `json:"create_title,omitempty"`
	CreateAttempted bool        `json:"create_attempted,omitempty"`
	Enabled         bool        `json:"enabled"`
	Destination     Destination `json:"destination"`
	Digest          string      `json:"digest,omitempty"`
	LastSync        string      `json:"last_sync,omitempty"`
}

type storedConfig struct {
	Version int             `json:"version"`
	Links   map[string]Link `json:"links"`
}

type pending struct {
	revision uint64
	force    bool
	retryAt  time.Time
	status   string
	cancel   context.CancelFunc
}

type Status struct {
	Creating          bool   `json:"creating"`
	CreationUncertain bool   `json:"creation_uncertain"`
	Available         bool   `json:"available"`
	Account           string `json:"account,omitempty"`
	Enabled           bool   `json:"enabled"`
	URL               string `json:"url,omitempty"`
	State             string `json:"state"`
	Message           string `json:"message,omitempty"`
	LastSync          string `json:"last_sync,omitempty"`
}

type Sync struct {
	mu        sync.Mutex
	file      string
	client    Publisher
	account   string
	problem   string
	configErr error
	links     map[string]Link
	jobs      map[string]*pending
	wake      chan struct{}
}

func Open(path string, client Publisher, account, problem string) *Sync {
	s := &Sync{file: path, client: client, account: account, problem: problem,
		links: map[string]Link{}, jobs: map[string]*pending{}, wake: make(chan struct{}, 1)}
	if err := s.load(); err != nil {
		s.configErr = errors.New("Could not read the Google Sheets settings file.")
	}
	for id, link := range s.links {
		if link.Enabled {
			s.schedule(id, false)
		}
	}
	return s
}

func (s *Sync) load() error {
	info, err := os.Lstat(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return errors.New("invalid Google Sheets settings file")
	}
	data, err := os.ReadFile(s.file)
	if err != nil {
		return err
	}
	var config storedConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return err
	}
	if config.Version != 1 || config.Links == nil {
		return errors.New("unsupported Google Sheets settings format")
	}
	for _, link := range config.Links {
		d := link.Destination
		if d.Tab <= 0 || len(d.Marker) != 26 || !sheetIDPattern.MatchString(d.Marker) ||
			(!sheetIDPattern.MatchString(d.Spreadsheet) && !(d.Spreadsheet == "" && link.CreateTitle != "")) {
			return errors.New("invalid Google Sheets destination")
		}
	}
	s.links = config.Links
	return nil
}

func (s *Sync) save(id string, link Link) error {
	updated := maps.Clone(s.links)
	updated[id] = link
	data, err := json.MarshalIndent(storedConfig{Version: 1, Links: updated}, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivateFile(s.file, data); err != nil {
		return err
	}
	s.links = updated
	return nil
}

func (s *Sync) Status(id string) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, exists := s.links[id]
	status := Status{Available: s.client != nil && s.configErr == nil, Account: s.account, Enabled: link.Enabled,
		LastSync: link.LastSync, State: "off", Message: s.problem}
	if exists && link.Destination.Spreadsheet != "" {
		status.URL = link.Destination.URL()
	}
	status.Creating = exists && link.Destination.Spreadsheet == "" && link.Enabled
	job := s.jobs[id]
	status.CreationUncertain = status.Creating && link.CreateAttempted && job != nil && job.cancel == nil
	if s.configErr != nil {
		status.Message = s.configErr.Error()
	} else if link.Enabled && s.client == nil {
		status.State = "paused"
	} else if job := s.jobs[id]; job != nil {
		status.State = "pending"
		if job.cancel != nil {
			status.State = "syncing"
		} else if job.status != "" {
			status.State, status.Message = "retry", job.status
		}
	} else if link.Enabled {
		status.State = "synced"
	}
	return status
}

func (s *Sync) Connect(id, input string) error {
	target, err := spreadsheetID(input)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configErr != nil {
		return s.configErr
	}
	if s.client == nil {
		return errors.New("Sign in to Google before connecting a spreadsheet.")
	}
	link := s.links[id]
	if link.Destination.Spreadsheet != target {
		link = Link{Destination: newDestination(target)}
	}
	link.Enabled = true
	if err := s.save(id, link); err != nil {
		return errors.New("Could not save the spreadsheet connection locally.")
	}
	s.cancel(id)
	s.schedule(id, true)
	return nil
}

func (s *Sync) Create(id, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configErr != nil {
		return s.configErr
	}
	if _, ok := s.client.(Creator); !ok {
		return errors.New("Sign in to Google before creating a spreadsheet.")
	}
	link := s.links[id]
	if link.Destination.Marker == "" {
		link = Link{Destination: newDestination(""), CreateTitle: title}
	}
	link.Enabled = true
	if err := s.save(id, link); err != nil {
		return errors.New("Could not save the spreadsheet creation request locally.")
	}
	s.schedule(id, false)
	return nil
}

func (s *Sync) RetryCreation(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	link, job := s.links[id], s.jobs[id]
	if !link.Enabled || link.Destination.Spreadsheet != "" || !link.CreateAttempted ||
		job == nil || job.cancel != nil {
		return errors.New("There is no uncertain spreadsheet creation to retry.")
	}
	link.CreateAttempted = false
	if err := s.save(id, link); err != nil {
		return errors.New("Could not save the retry request locally.")
	}
	s.schedule(id, true)
	return nil
}

func (s *Sync) Pause(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configErr != nil {
		return s.configErr
	}
	if link := s.links[id]; link.Enabled {
		link.Enabled = false
		if err := s.save(id, link); err != nil {
			return errors.New("Could not pause the spreadsheet connection locally.")
		}
		s.cancel(id)
	}
	return nil
}

func (s *Sync) cancel(id string) {
	if job := s.jobs[id]; job != nil && job.cancel != nil {
		job.cancel()
	}
	delete(s.jobs, id)
}

func (s *Sync) Request(id string, force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links[id].Enabled {
		s.schedule(id, force)
	}
}

func (s *Sync) schedule(id string, force bool) {
	if s.client == nil || s.configErr != nil {
		return
	}
	if s.jobs[id] == nil {
		s.jobs[id] = &pending{}
	}
	job := s.jobs[id]
	job.revision++
	if force {
		job.force = true
		job.retryAt = time.Time{}
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Sync) Run(ctx context.Context, snapshot func(string) ([][]any, error)) {
	if s.client == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
		s.mu.Lock()
		var ids []string
		for id, job := range s.jobs {
			if !time.Now().Before(job.retryAt) {
				ids = append(ids, id)
			}
		}
		s.mu.Unlock()
		for _, id := range ids {
			s.process(ctx, id, snapshot)
		}
	}
}

func (s *Sync) process(ctx context.Context, id string, snapshot func(string) ([][]any, error)) {
	s.mu.Lock()
	job := s.jobs[id]
	if job == nil || time.Now().Before(job.retryAt) || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	link, revision, force := s.links[id], job.revision, job.force
	work, cancel := context.WithCancel(ctx)
	job.cancel = cancel
	s.mu.Unlock()
	defer cancel()

	var err error
	if link.Destination.Spreadsheet == "" {
		link, err = s.create(work, id, job, link)
	}
	var digest string
	if err == nil {
		digest, err = s.publish(work, id, snapshot, link, force)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if job != s.jobs[id] {
		return
	}
	job.cancel = nil
	if err == nil && (digest != link.Digest || force) {
		link.Digest = digest
		link.LastSync = time.Now().UTC().Format(time.RFC3339)
		if err = s.save(id, link); err != nil {
			err = errors.New("Google received the update. Could not record its receipt locally, so Grader will retry.")
		}
	}
	if err != nil {
		job.status = err.Error()
		job.retryAt = time.Now().Add(retryDelay)
	} else if job.revision == revision {
		delete(s.jobs, id)
	} else {
		job.status = ""
	}
}

func (s *Sync) saveCreation(ctx context.Context, id string, job *pending, link Link) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs[id] != job || ctx.Err() != nil {
		return context.Canceled
	}
	if err := s.save(id, link); err != nil {
		return errors.New("Could not save spreadsheet creation progress locally.")
	}
	return nil
}

func (s *Sync) create(ctx context.Context, id string, job *pending, link Link) (Link, error) {
	creator, ok := s.client.(Creator)
	if !ok {
		return link, errors.New("Google spreadsheet creation is unavailable.")
	}

	found, err := creator.FindSpreadsheet(ctx, link.Destination.Marker)
	if err != nil {
		return link, err
	}
	if found == "" {
		if link.CreateAttempted {
			return link, errors.New("Google may have created the spreadsheet. Grader will search Drive again before retrying.")
		}
		// Persist intent before sending the non-idempotent create request.
		link.CreateAttempted = true
		if err := s.saveCreation(ctx, id, job, link); err != nil {
			return link, err
		}
		found, err = creator.CreateSpreadsheet(ctx, link.CreateTitle, link.Destination.Marker)
		if err != nil {
			if rejectedCreation(err) {
				link.CreateAttempted = false
				if saveErr := s.saveCreation(ctx, id, job, link); saveErr != nil {
					return link, saveErr
				}
			}
			return link, err
		}
	}

	link.Destination.Spreadsheet = found
	link.CreateAttempted = false
	if err := s.saveCreation(ctx, id, job, link); err != nil {
		return link, err
	}
	return link, nil
}

func (s *Sync) publish(ctx context.Context, id string, snapshot func(string) ([][]any, error), link Link, force bool) (string, error) {
	rows, err := snapshot(id)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 || len(rows[0]) == 0 {
		return "", errors.New("No grade snapshot yet. Grader will retry.")
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return "", errors.New("Could not read the saved grades for sync.")
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if force || digest != link.Digest {
		if err := s.client.Publish(ctx, link.Destination, rows); err != nil {
			return "", err
		}
	}
	return digest, nil
}
