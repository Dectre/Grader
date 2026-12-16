package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"grader/internal/api"
)

func TestOfflineViewerAssetsAreServed(t *testing.T) {
	server := api.NewServer(staticFS)
	for _, test := range []struct{ path, mime, body string }{
		{"/viewer/", "text/html", "Submission viewer"},
		{"/viewer/viewer.mjs", "javascript", "pdf.worker.min.mjs"},
		{"/viewer/pdf.min.mjs", "javascript", "Mozilla"},
		{"/viewer/pdf.worker.min.mjs", "javascript", "Mozilla"},
		{"/viewer/pdf_viewer.css", "text/css", ".pdfViewer"},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.ServeHTTP(response, httptest.NewRequest("GET", test.path, nil))
			if response.Code != 200 {
				t.Fatal(response.Code)
			}
			if !strings.Contains(response.Header().Get("Content-Type"), test.mime) || !strings.Contains(response.Body.String(), test.body) {
				t.Fatal("embedded viewer file did not match its expected type or contents")
			}
		})
	}
}
