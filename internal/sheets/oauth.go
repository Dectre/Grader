package sheets

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"
)

// Release builders can inject the public desktop client identity with -ldflags.
var EmbeddedClientID, EmbeddedClientSecret string

const tokenFile = ".grader-google-login.json"

type OAuth struct {
	config oauth2.Config
	http   *http.Client
}

type Login struct {
	ClientID string       `json:"client_id"`
	Subject  string       `json:"subject"`
	Scope    string       `json:"scope"`
	Email    string       `json:"email"`
	Token    oauth2.Token `json:"token"`
}

func LoadOAuth(path string) (*OAuth, error) {
	id, secret := EmbeddedClientID, EmbeddedClientSecret
	if path != "" {
		data, err := readPrivateFile(path)
		if err != nil {
			return nil, errors.New("Could not read the Grader OAuth client configuration.")
		}
		var config struct {
			Installed struct {
				ID     string `json:"client_id"`
				Secret string `json:"client_secret"`
			} `json:"installed"`
		}
		if json.Unmarshal(data, &config) != nil {
			return nil, errors.New("Could not read the Grader OAuth client configuration.")
		}
		id, secret = config.Installed.ID, config.Installed.Secret
	}
	if !strings.HasSuffix(id, ".apps.googleusercontent.com") || secret == "" {
		return nil, errors.New("Google sign-in needs a Desktop OAuth client configured in this Grader build.")
	}
	return &OAuth{
		config: oauth2.Config{
			ClientID: id, ClientSecret: secret,
			Endpoint: oauth2.Endpoint{
				AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: tokenURL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
			Scopes: []string{fileScope, "openid", "email"},
		},
		http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: refuseRedirect},
	}, nil
}

func (a *OAuth) context(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, a.http)
}

func (a *OAuth) Begin(ctx context.Context) (string, func() (Login, error), error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, errors.New("Could not start Google sign-in on this computer.")
	}
	host := listener.Addr().String()
	config := a.config
	config.RedirectURL = "http://" + host + "/callback"
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	code := make(chan string, 1)
	var received atomic.Bool
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			query := r.URL.Query()
			if r.Host != host || r.Method != http.MethodGet || r.URL.Path != "/callback" ||
				subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 ||
				!received.CompareAndSwap(false, true) {
				http.Error(w, "Invalid Google sign-in response.", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "Return to Grader to see your sign-in status. You can close this tab.")
			if query.Get("error") != "" {
				code <- ""
				return
			}
			code <- query.Get("code")
		})}
	go func() { _ = server.Serve(listener) }()
	url := config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent select_account"))
	return url, func() (Login, error) {
		defer server.Close()
		select {
		case <-ctx.Done():
			return Login{}, errors.New("Google sign-in expired. Start it again.")
		case value := <-code:
			if value == "" {
				return Login{}, errors.New("Google sign-in was cancelled or declined.")
			}
			return a.exchange(ctx, config, value, verifier)
		}
	}, nil
}

func (a *OAuth) exchange(ctx context.Context, config oauth2.Config, code, verifier string) (Login, error) {
	token, err := config.Exchange(a.context(ctx), code, oauth2.VerifierOption(verifier))
	if err != nil || token.RefreshToken == "" {
		return Login{}, errors.New("Google did not authorize offline access. Try signing in again.")
	}
	if granted, ok := token.Extra("scope").(string); ok && !slices.Contains(strings.Fields(granted), fileScope) {
		return Login{}, errors.New("Google Sheets access was declined. Sign in again and allow spreadsheet access.")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return Login{}, err
	}
	token.SetAuthHeader(request)
	response, err := a.http.Do(request)
	if err != nil {
		return Login{}, errors.New("Could not verify the signed-in Google account.")
	}
	defer response.Body.Close()
	var profile struct {
		Subject string `json:"sub"`
		Email   string `json:"email"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&profile) != nil ||
		profile.Subject == "" || profile.Email == "" {
		return Login{}, errors.New("Could not verify the signed-in Google account.")
	}
	return Login{ClientID: config.ClientID, Subject: profile.Subject, Scope: fileScope, Email: profile.Email, Token: *token}, nil
}

func (a *OAuth) Restore() (Login, error) {
	data, err := readPrivateFile(tokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return Login{}, nil
	}
	var login Login
	if err != nil || json.Unmarshal(data, &login) != nil || login.ClientID != a.config.ClientID ||
		login.Subject == "" || login.Email == "" || login.Token.RefreshToken == "" || login.Scope != fileScope {
		return Login{}, errors.New("Saved Google sign-in could not be restored. Sign in again.")
	}
	return login, nil
}

func (login Login) Save() error {
	// The short-lived bearer token is kept in memory. Only the refresh token is restored.
	login.Token = oauth2.Token{RefreshToken: login.Token.RefreshToken}
	encoded, err := json.Marshal(login)
	if err != nil {
		return err
	}
	return writePrivateFile(tokenFile, encoded)
}

func ForgetLogin() error {
	err := os.Remove(tokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (login Login) SettingsPath() string {
	hash := sha256.Sum256([]byte(login.Subject))
	return "google-sheets-user-" + hex.EncodeToString(hash[:]) + ".json"
}

func (a *OAuth) Client(ctx context.Context, login Login) *Client {
	tokenSource := a.config.TokenSource(a.context(ctx), &login.Token)
	client := &http.Client{
		Timeout: a.http.Timeout, CheckRedirect: refuseRedirect,
		Transport: &oauth2.Transport{Source: tokenSource, Base: a.http.Transport},
	}
	return &Client{endpoint: endpoint, http: client, account: login.Email}
}

func readPrivateFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil, errors.New("invalid Google credentials file")
	}
	return os.ReadFile(path)
}

func writePrivateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".grader-sheets-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
