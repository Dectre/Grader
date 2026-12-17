package sheets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeSpreadsheetCreation(t *testing.T) {
	marker := newDestination("").Marker
	requests := 0
	client := &Client{http: &http.Client{Transport: routeFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "www.googleapis.com" || r.URL.Path != "/drive/v3/files" {
			t.Fatal("wrong native Drive endpoint", r.URL)
		}
		var result string
		switch r.Method {
		case http.MethodGet:
			if query := r.URL.Query().Get("q"); !strings.Contains(query, marker) || !strings.Contains(query, "application/vnd.google-apps.spreadsheet") {
				t.Fatal("missing creation marker or native file type", query)
			}
			result = `{"files":[{"id":"native_sheet"}]}`
		case http.MethodPost:
			var body struct {
				Name          string
				MimeType      string
				AppProperties map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Name != "Grader - Lab" || body.MimeType != "application/vnd.google-apps.spreadsheet" || body.AppProperties["graderCreation"] != marker {
				t.Fatal("wrong native Sheet metadata", body)
			}
			result = `{"id":"native_sheet"}`
		default:
			t.Fatal("unexpected method", r.Method)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}}
	if id, err := client.CreateSpreadsheet(t.Context(), "Grader - Lab", marker); err != nil || id != "native_sheet" {
		t.Fatal(id, err)
	}
	if id, err := client.FindSpreadsheet(t.Context(), marker); err != nil || id != "native_sheet" || requests != 2 {
		t.Fatal(id, err, requests)
	}
}

type creationPublisher struct {
	publishFunc
	offline bool
	created int
	marker  string
}

func (p *creationPublisher) FindSpreadsheet(_ context.Context, marker string) (string, error) {
	if p.offline {
		return "", errors.New("offline")
	}
	if p.marker == marker {
		return "native_sheet", nil
	}
	return "", nil
}

func (p *creationPublisher) CreateSpreadsheet(_ context.Context, title, marker string) (string, error) {
	p.created++
	p.marker = marker
	return "", errors.New("lost response after file creation")
}

func TestCreateSpreadsheetRecoversAndSyncsLatestGrades(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sync.json")
	score := 1.0
	var sent []float64
	provider := &creationPublisher{offline: true, publishFunc: func(_ context.Context, d Destination, rows [][]any) error {
		if d.Spreadsheet != "native_sheet" {
			t.Fatal("incorrect destination", d)
		}
		sent = append(sent, rows[1][1].(float64))
		return nil
	}}
	snapshot := func(string) ([][]any, error) { return [][]any{{"ID", "Score"}, {"0001", score}}, nil }
	runner := Open(path, provider, "user@example.test", "")
	if err := runner.Create("lab", "Grader - Lab"); err != nil {
		t.Fatal(err)
	}
	runner.process(t.Context(), "lab", snapshot)
	if status := runner.Status("lab"); !status.Creating || status.CreationUncertain || provider.created != 0 {
		t.Fatal(status, provider.created)
	}
	provider.offline = false
	runner = Open(path, provider, "user@example.test", "")
	runner.process(t.Context(), "lab", snapshot)
	if status := runner.Status("lab"); !status.Creating || !status.CreationUncertain || provider.created != 1 {
		t.Fatal(status, provider.created)
	}
	score = 7
	runner = Open(path, provider, "user@example.test", "")
	runner.process(t.Context(), "lab", snapshot)
	if status := runner.Status("lab"); status.Creating || status.State != "synced" || !strings.Contains(status.URL, "/native_sheet/") || len(sent) != 1 || sent[0] != 7 || provider.created != 1 {
		t.Fatal(status, sent, provider.created)
	}
	score = 8
	runner.Request("lab", false)
	runner.process(t.Context(), "lab", snapshot)
	if len(sent) != 2 || sent[1] != 8 || provider.created != 1 {
		t.Fatal(sent, provider.created)
	}
}
