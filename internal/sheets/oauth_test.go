package sheets

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDesktopOAuthRejectsWrongStateAndRestoresOfflineAccess(t *testing.T) {
	t.Chdir(t.TempDir())
	const id = "synthetic.apps.googleusercontent.com"
	if err := os.WriteFile("desktop.json", []byte(`{"installed":{"client_id":"synthetic.apps.googleusercontent.com","client_secret":"synthetic"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	auth, err := LoadOAuth("desktop.json")
	if err != nil {
		t.Fatal(err)
	}

	var exchanges, refreshes int
	auth.http.Transport = routeFunc(func(r *http.Request) (*http.Response, error) {
		reply := `{}`
		switch {
		case r.URL.String() == tokenURL:
			payload, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			form, err := url.ParseQuery(string(payload))
			if err != nil {
				return nil, err
			}
			if form.Get("client_id") != id {
				t.Fatal("wrong OAuth client", form.Get("client_id"))
			}
			switch form.Get("grant_type") {
			case "authorization_code":
				exchanges++
				if form.Get("code") != "accepted-test-code" || form.Get("code_verifier") == "" {
					t.Fatal("missing authorization code or PKCE verifier")
				}
				reply = `{"access_token":"initial","refresh_token":"synthetic-refresh","token_type":"Bearer","expires_in":3600}`
			case "refresh_token":
				refreshes++
				if form.Get("refresh_token") != "synthetic-refresh" {
					t.Fatal("wrong stored refresh token")
				}
				reply = `{"access_token":"renewed","token_type":"Bearer","expires_in":3600}`
			default:
				t.Fatal("unsupported token request")
			}
		case r.URL.String() == "https://openidconnect.googleapis.com/v1/userinfo":
			if r.Header.Get("Authorization") != "Bearer initial" {
				t.Fatal("user info request lacks OAuth token")
			}
			reply = `{"sub":"synthetic-user","email":"test@example.test"}`
		case strings.HasPrefix(r.URL.String(), endpoint+"workbook"):
			if r.Header.Get("Authorization") != "Bearer renewed" {
				t.Fatal("connection did not renew the stored login")
			}
			if r.Method == http.MethodGet {
				reply = `{"sheets":[]}`
			}
		default:
			t.Fatal("unexpected OAuth endpoint", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	location, finish, err := auth.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	query := dest.Query()
	if dest.Host != "accounts.google.com" || query.Get("access_type") != "offline" ||
		query.Get("code_challenge_method") != "S256" || query.Get("state") == "" {
		t.Fatal("OAuth request does not use offline authorization, PKCE and state")
	}
	if !strings.Contains(query.Get("scope"), fileScope) || strings.Contains(query.Get("scope"), scope) {
		t.Fatal("wrong Drive file scope", query.Get("scope"))
	}
	redirect := query.Get("redirect_uri")
	if !strings.HasPrefix(redirect, "http://127.0.0.1:") {
		t.Fatal("callback is not loopback-only")
	}
	browser := &http.Client{Timeout: 2 * time.Second}
	callback := func(state string, status int) {
		t.Helper()
		target := redirect + "?" + url.Values{"state": {state}, "code": {"accepted-test-code"}}.Encode()
		res, err := browser.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != status {
			t.Fatal(res.Status)
		}
	}
	callback("wrong", 400)
	callback(query.Get("state"), 200)
	login, err := finish()
	if err != nil || login.Subject != "synthetic-user" || login.Email != "test@example.test" || exchanges != 1 {
		t.Fatal(login.Subject, err)
	}
	if err := login.Save(); err != nil {
		t.Fatal(err)
	}
	restored, err := auth.Restore()
	if err != nil || restored.Token.AccessToken != "" || restored.SettingsPath() != login.SettingsPath() ||
		restored.SettingsPath() == (Login{Subject: "different-user"}).SettingsPath() {
		t.Fatal("lost refresh credentials or mixed account settings", err)
	}
	if err := auth.Client(t.Context(), restored).Publish(t.Context(), newDestination("workbook"), [][]any{{"ID"}, {"0001"}}); err != nil || refreshes != 1 {
		t.Fatal("offline refresh failed", err)
	}
	if err := ForgetLogin(); err != nil {
		t.Fatal(err)
	}
	if restored, err := auth.Restore(); err != nil || restored.Subject != "" {
		t.Fatal("local login not forgotten", err)
	}
}
