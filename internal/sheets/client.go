package sheets

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

const (
	endpoint   = "https://sheets.googleapis.com/v4/spreadsheets/"
	tokenURL   = "https://oauth2.googleapis.com/token"
	scope      = "https://www.googleapis.com/auth/spreadsheets"
	fileScope  = "https://www.googleapis.com/auth/drive.file"
	driveFiles = "https://www.googleapis.com/drive/v3/files"
	markerKey  = "grader.managed"
)

var sheetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,160}$`)

type Destination struct {
	Spreadsheet string `json:"spreadsheet"`
	Tab         int    `json:"tab"`
	Marker      string `json:"marker"`
}

func (d Destination) URL() string {
	return fmt.Sprintf("https://docs.google.com/spreadsheets/d/%s/edit#gid=%d", d.Spreadsheet, d.Tab)
}

func spreadsheetID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if sheetIDPattern.MatchString(input) {
		return input, nil
	}
	parsed, err := url.Parse(input)
	if err == nil && parsed.Scheme == "https" && parsed.Host == "docs.google.com" && parsed.User == nil {
		path := strings.Split(parsed.Path, "/")
		if len(path) >= 4 && path[1] == "spreadsheets" && path[2] == "d" && sheetIDPattern.MatchString(path[3]) {
			return path[3], nil
		}
	}
	return "", errors.New("Enter a Google Sheets link or spreadsheet ID.")
}

type Client struct {
	endpoint string
	http     *http.Client
	account  string
}

func LoadClient(ctx context.Context, path string) (*Client, error) {
	return loadClient(ctx, path, http.DefaultTransport)
}

func loadClient(ctx context.Context, path string, transport http.RoundTripper) (*Client, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("Could not open the Google service account key.")
	}
	defer file.Close()
	var key struct {
		Type  string `json:"type"`
		Email string `json:"client_email"`
		Key   string `json:"private_key"`
		KeyID string `json:"private_key_id"`
	}
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	if err := decoder.Decode(&key); err != nil || key.Type != "service_account" || key.Email == "" || key.Key == "" {
		return nil, errors.New("Expected a Google service account JSON key.")
	}
	config := jwt.Config{Email: key.Email, PrivateKey: []byte(key.Key), PrivateKeyID: key.KeyID,
		TokenURL: tokenURL, Scopes: []string{scope}}
	base := &http.Client{Timeout: 10 * time.Second, CheckRedirect: refuseRedirect, Transport: transport}
	tokenSource := config.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, base))
	client := &http.Client{
		Timeout: base.Timeout, CheckRedirect: refuseRedirect, Transport: &oauth2.Transport{Source: tokenSource, Base: transport},
	}
	return &Client{endpoint: endpoint, http: client, account: key.Email}, nil
}

func (c *Client) Account() string { return c.account }

func refuseRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

func newDestination(id string) Destination {
	var random [4]byte
	rand.Read(random[:])
	tab := int(binary.BigEndian.Uint32(random[:])%2147483646) + 1
	return Destination{Spreadsheet: id, Tab: tab, Marker: rand.Text()}
}

type grid struct {
	Rows    int `json:"rowCount"`
	Columns int `json:"columnCount"`
	Frozen  int `json:"frozenRowCount,omitempty"`
}

type sheetProperties struct {
	ID    int    `json:"sheetId"`
	Title string `json:"title,omitempty"`
	Grid  grid   `json:"gridProperties"`
}

type cloudSheet struct {
	Properties sheetProperties `json:"properties"`
	Metadata   []struct {
		Key   string `json:"metadataKey"`
		Value string `json:"metadataValue"`
	} `json:"developerMetadata"`
}

type cell struct {
	Value map[string]any `json:"userEnteredValue,omitempty"`
}

type row struct {
	Values []cell `json:"values"`
}

func typedRows(values [][]any) []row {
	rows := make([]row, 0, len(values))
	for _, values := range values {
		cells := make([]cell, len(values))
		for i, value := range values {
			switch value := value.(type) {
			case string:
				if value != "" {
					cells[i].Value = map[string]any{"stringValue": value}
				}
			case float64:
				cells[i].Value = map[string]any{"numberValue": value}
			case bool:
				cells[i].Value = map[string]any{"boolValue": value}
			}
		}
		rows = append(rows, row{Values: cells})
	}
	return rows
}

func (c *Client) Publish(ctx context.Context, d Destination, values [][]any) error {
	base := c.endpoint + d.Spreadsheet
	var book struct {
		Sheets []cloudSheet `json:"sheets"`
	}
	fields := url.Values{"fields": {"sheets(properties(sheetId,gridProperties),developerMetadata(metadataKey,metadataValue))"}}
	if err := c.call(ctx, http.MethodGet, base+"?"+fields.Encode(), nil, &book); err != nil {
		return err
	}
	required := grid{Rows: len(values), Columns: len(values[0]), Frozen: 1}
	var existing *cloudSheet
	for i := range book.Sheets {
		if book.Sheets[i].Properties.ID == d.Tab {
			existing = &book.Sheets[i]
			break
		}
	}

	var updates []map[string]any
	if existing == nil {
		updates = append(updates,
			map[string]any{"addSheet": map[string]any{"properties": sheetProperties{
				ID: d.Tab, Title: "Grader " + d.Marker[:10], Grid: required,
			}}},
			map[string]any{"createDeveloperMetadata": map[string]any{"developerMetadata": map[string]any{
				"metadataKey": markerKey, "metadataValue": d.Marker, "visibility": "DOCUMENT",
				"location": map[string]int{"sheetId": d.Tab},
			}}},
		)
	} else {
		owned := false
		for _, tag := range existing.Metadata {
			owned = owned || tag.Key == markerKey && tag.Value == d.Marker
		}
		if !owned {
			return errors.New("The destination tab belongs to something else. Connect a different spreadsheet.")
		}
		current := existing.Properties.Grid
		required.Rows = max(current.Rows, required.Rows)
		required.Columns = max(current.Columns, required.Columns)
		if current.Rows != required.Rows || current.Columns != required.Columns {
			updates = append(updates, map[string]any{"updateSheetProperties": map[string]any{
				"properties": sheetProperties{ID: d.Tab, Grid: required},
				"fields":     "gridProperties(rowCount,columnCount)",
			}})
		}
	}
	updates = append(updates, map[string]any{"updateCells": map[string]any{
		"range": map[string]int{"sheetId": d.Tab, "startRowIndex": 0, "startColumnIndex": 0,
			"endRowIndex": required.Rows, "endColumnIndex": required.Columns},
		"fields": "userEnteredValue", "rows": typedRows(values),
	}})
	return c.call(ctx, http.MethodPost, base+":batchUpdate", map[string]any{"requests": updates}, nil)
}

func (c *Client) call(ctx context.Context, method, target string, body, result any) error {
	var data io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return errors.New("Could not prepare the spreadsheet update.")
		}
		data = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, data)
	if err != nil {
		return errors.New("The spreadsheet destination is invalid.")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		var oauthError *oauth2.RetrieveError
		if errors.As(err, &oauthError) && oauthError.Response != nil && oauthError.Response.StatusCode < 500 {
			return errors.New("Google could not renew access. Sign in again or check the configured credentials.")
		}
		return errors.New("Could not reach Google Sheets. Grader will retry.")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusCreated:
		if result != nil {
			if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(result); err != nil {
				return errors.New("Google Sheets returned an unreadable response.")
			}
		}
		return nil
	case http.StatusUnauthorized:
		return serviceError(response.StatusCode, "Google rejected the authorization. Sign in again or check the configured credentials.")
	case http.StatusForbidden:
		return serviceError(response.StatusCode, "Google denied access. Check that the Sheets and Drive APIs are enabled and this account has access to the file.")
	case http.StatusNotFound:
		return serviceError(response.StatusCode, "Google could not find the spreadsheet. Check the link and sharing.")
	case http.StatusTooManyRequests:
		return serviceError(response.StatusCode, "Google is rate limiting updates. Grader will retry.")
	default:
		return serviceError(response.StatusCode, fmt.Sprintf("Google rejected the request (HTTP %d). Grader will retry.", response.StatusCode))
	}
}

type httpError struct {
	status  int
	message string
}

func (e *httpError) Error() string { return e.message }

func serviceError(status int, message string) error {
	return &httpError{status: status, message: message}
}

// A definite rejection did not create a file. Ambiguous failures require a
// lookup before sending another create request.
func rejectedCreation(err error) bool {
	var response *httpError
	return errors.As(err, &response) && response.status >= 400 && response.status < 500 && response.status != http.StatusRequestTimeout
}

func (c *Client) FindSpreadsheet(ctx context.Context, marker string) (string, error) {
	if len(marker) != 26 || !sheetIDPattern.MatchString(marker) {
		return "", errors.New("Invalid spreadsheet creation reference.")
	}
	query := url.Values{
		"q":        {fmt.Sprintf("trashed = false and mimeType = 'application/vnd.google-apps.spreadsheet' and appProperties has { key='graderCreation' and value='%s' }", marker)},
		"fields":   {"files(id),nextPageToken,incompleteSearch"},
		"pageSize": {"100"},
	}
	var result struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
		Next       string `json:"nextPageToken"`
		Incomplete bool   `json:"incompleteSearch"`
	}
	if err := c.call(ctx, http.MethodGet, driveFiles+"?"+query.Encode(), nil, &result); err != nil {
		return "", err
	}
	if len(result.Files) > 1 || result.Next != "" || result.Incomplete {
		return "", errors.New("Google Drive returned an ambiguous spreadsheet search. Review the files in Drive.")
	}
	if len(result.Files) == 1 {
		if !sheetIDPattern.MatchString(result.Files[0].ID) {
			return "", errors.New("Google Drive returned an invalid spreadsheet ID.")
		}
		return result.Files[0].ID, nil
	}
	return "", nil
}

func (c *Client) CreateSpreadsheet(ctx context.Context, title, marker string) (string, error) {
	var file struct {
		ID string `json:"id"`
	}
	body := map[string]any{
		"name":          title,
		"mimeType":      "application/vnd.google-apps.spreadsheet",
		"appProperties": map[string]string{"graderCreation": marker},
	}
	if err := c.call(ctx, http.MethodPost, driveFiles+"?fields=id", body, &file); err != nil {
		return "", err
	}
	if !sheetIDPattern.MatchString(file.ID) {
		return "", errors.New("Google created a file but returned no usable ID. Searching Drive to recover it.")
	}
	return file.ID, nil
}
