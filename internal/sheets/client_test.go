package sheets

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPublishOwnsOnlyManagedTabEvenAfterLostResponse(t *testing.T) {
	var creates, calls atomic.Int32
	var owned atomic.Bool
	target := newDestination("abcd1234")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /abcd1234":
			if owned.Load() {
				fmt.Fprintf(w, `{"sheets":[{"properties":{"sheetId":0}},{"properties":{"sheetId":%d,"gridProperties":{"rowCount":2,"columnCount":4}},"developerMetadata":[{"metadataKey":"grader.managed","metadataValue":%q}]}]}`, target.Tab, target.Marker)
			} else {
				fmt.Fprint(w, `{"sheets":[{"properties":{"sheetId":0}}]}`)
			}
		case "POST /abcd1234:batchUpdate":
			var batch struct {
				Requests []map[string]json.RawMessage `json:"requests"`
			}
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				t.Errorf("decode batch: %v", err)
				w.WriteHeader(400)
				return
			}
			if len(batch.Requests) == 0 {
				t.Error("empty batch")
				w.WriteHeader(400)
				return
			}
			if len(batch.Requests) == 3 && batch.Requests[0]["addSheet"] != nil && batch.Requests[1]["createDeveloperMetadata"] != nil {
				creates.Add(1)
			}
			cells := string(batch.Requests[len(batch.Requests)-1]["updateCells"])
			for _, value := range []string{`"stringValue":"0002"`, `"stringValue":"=1+2"`, `"numberValue":0`, `"boolValue":false`,
				fmt.Sprintf(`"sheetId":%d`, target.Tab), `"fields":"userEnteredValue"`} {
				if !strings.Contains(cells, value) {
					t.Errorf("missing %s in %s", value, cells)
				}
			}
			if strings.Contains(cells, "formulaValue") {
				t.Error("note would execute as a formula")
			}
			owned.Store(true)
			if calls.Add(1) == 1 {
				// Simulate the update reaching Google before the response is lost.
				w.WriteHeader(503)
			} else {
				fmt.Fprint(w, "{}")
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	client := &Client{endpoint: server.URL + "/", http: server.Client()}
	values := [][]any{{"ID", "Note", "Score", "Absent"}, {"0002", "=1+2", 0.0, false}}
	if err := client.Publish(t.Context(), target, values); err == nil {
		t.Fatal("failed response reported as success")
	}
	if err := client.Publish(t.Context(), target, values); err != nil {
		t.Fatal(err)
	}
	if creates.Load() != 1 || calls.Load() != 2 {
		t.Fatal("retry did not reuse the tab")
	}
	foreign := target
	foreign.Marker = newDestination("abcd1234").Marker
	if err := client.Publish(t.Context(), foreign, values); err == nil || calls.Load() != 2 {
		t.Fatal("client attempted to overwrite a tab it does not own", err)
	}
}

func TestSpreadsheetLinkParsing(t *testing.T) {
	for _, input := range []string{"abcd_123", "https://docs.google.com/spreadsheets/d/abcd_123/edit#gid=1"} {
		if id, err := spreadsheetID(input); err != nil || id != "abcd_123" {
			t.Fatal(id, err)
		}
	}
	for _, input := range []string{"", "https://example.test/spreadsheets/d/abcd_123/edit", "https://docs.google.com@elsewhere.test/spreadsheets/d/abcd_123", "file:///local"} {
		if _, err := spreadsheetID(input); err == nil {
			t.Fatal("accepted", input)
		}
	}
}

type publishFunc func(context.Context, Destination, [][]any) error

func (publish publishFunc) Publish(ctx context.Context, d Destination, rows [][]any) error {
	return publish(ctx, d, rows)
}

type routeFunc func(*http.Request) (*http.Response, error)

func (route routeFunc) RoundTrip(r *http.Request) (*http.Response, error) { return route(r) }

func TestServiceAccountUsesGoogleTokenEndpointAndScopedAuthorization(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	const email = "grader@synthetic-project.iam.gserviceaccount.com"
	credentials, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": email, "private_key": string(encoded),
		"token_uri": "https://unexpected.test/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "synthetic-key.json")
	if err := os.WriteFile(path, credentials, 0600); err != nil {
		t.Fatal(err)
	}
	var tokenCalls, sheetCalls int
	transport := routeFunc(func(request *http.Request) (*http.Response, error) {
		reply := `{}`
		if request.URL.String() == tokenURL {
			tokenCalls++
			data, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			form, err := url.ParseQuery(string(data))
			if err != nil {
				return nil, err
			}
			assertion := strings.Split(form.Get("assertion"), ".")
			if len(assertion) != 3 {
				t.Fatal("missing signed JWT")
			}
			claims, err := base64.RawURLEncoding.DecodeString(assertion[1])
			if err != nil || !strings.Contains(string(claims), scope) || !strings.Contains(string(claims), email) ||
				!strings.Contains(string(claims), tokenURL) {
				t.Fatal("wrong JWT audience, issuer or scope", err)
			}
			reply = `{"access_token":"synthetic-token","token_type":"Bearer","expires_in":3600}`
		} else if strings.HasPrefix(request.URL.String(), endpoint+"workbook") {
			sheetCalls++
			if request.Header.Get("Authorization") != "Bearer synthetic-token" {
				t.Fatal("Sheets request lacks the access token")
			}
			if request.Method == http.MethodGet {
				reply = `{"sheets":[]}`
			}
		} else {
			t.Fatal("request left the explicit Google endpoints", request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	client, err := loadClient(t.Context(), path, transport)
	if err != nil || client.Account() != email {
		t.Fatal("could not load synthetic service account", err)
	}
	if err := client.Publish(t.Context(), newDestination("workbook"), [][]any{{"ID"}, {"0001"}}); err != nil {
		t.Fatal(err)
	}
	if tokenCalls != 1 || sheetCalls != 2 {
		t.Fatal(tokenCalls, sheetCalls)
	}
}
