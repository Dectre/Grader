package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"grader/internal/sheets"
)

type sheetPublisher func(context.Context, sheets.Destination, [][]any) error

func (publish sheetPublisher) Publish(ctx context.Context, d sheets.Destination, rows [][]any) error {
	return publish(ctx, d, rows)
}

func TestSheetSyncDoesNotBlockGradeSaveAndPublishesOnlyCommittedValues(t *testing.T) {
	server := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan [][]any, 1)
	release := make(chan struct{})
	next := make(chan [][]any, 1)
	calls := 0
	publisher := sheetPublisher(func(ctx context.Context, _ sheets.Destination, rows [][]any) error {
		calls++
		if calls == 1 {
			first <- rows
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		}
		next <- rows
		return nil
	})
	server.sheetSync = sheets.Open("sync-test.json", publisher, "grader@example.test", "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.sheetSync.Run(ctx, server.sheetSnapshot)
	}()
	defer func() { cancel(); <-done }()
	path := "/api/v1/assignments/HW9/sheets"
	if w := post(server, path, `{"action":"connect","spreadsheet":"workbook"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatal(w.Code, w.Body)
	}
	remote := httptest.NewRecorder()
	server.ServeHTTP(remote, httptest.NewRequest("GET", "https://device.test"+path, nil))
	if remote.Code != http.StatusForbidden {
		t.Fatal("remote client accessed integration settings", remote.Code)
	}
	if w := post(server, path, `{"action":"connect","spreadsheet":"workbook","confirm":true}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	timeout := time.After(4 * time.Second)
	select {
	case rows := <-first:
		if rows[1][2] != "0003" || rows[1][3] != "" {
			t.Fatal("unexpected initial export", rows)
		}
	case <-timeout:
		t.Fatal("initial sync did not run")
	}
	if w := post(server, gradePath, `{"grades":{"Q1":0,"Q2":7.125},"comments":"Saved","question_notes":{"Q1":"Per-question note"}}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	status := request(server, "GET", path, "", "")
	var settings sheets.Status
	if err := json.Unmarshal(status.Body.Bytes(), &settings); err != nil || settings.State != "syncing" || !strings.Contains(settings.URL, "/d/workbook/") {
		t.Fatal(settings, err)
	}
	close(release)
	select {
	case rows := <-next:
		values := rows[1]
		if values[2] != "0003" || values[3] != 0.0 || values[4] != 7.125 ||
			values[6] != "Saved" || values[10] != "Per-question note" {
			t.Fatal("sync lost saved grading data", values)
		}
	case <-timeout:
		t.Fatal("grade saved but never queued")
	}
}
