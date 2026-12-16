package main

import (
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"html/template"
	"log"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"grader/internal/api"
)

const pairingCookie = "grader_device"
const pairingWindow = 5 * time.Minute
const deviceTTL = 12 * time.Hour

type pairedDevice struct {
	ID       string
	Name     string
	Approved bool
	Until    time.Time
}

type lanAccess struct {
	mu        sync.Mutex
	now       func() time.Time
	origin    string
	host      string
	code      string
	expiry    time.Time
	remaining int
	devices   map[string]*pairedDevice
	server    *http.Server
	stopped   bool
}

func startLAN(address, host, certPath, keyPath string, grader http.Handler) (*lanAccess, error) {
	ip, port, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(ip) == nil || !net.ParseIP(ip).IsPrivate() {
		return nil, fmt.Errorf("LAN address must be a specific private IP and port")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return nil, fmt.Errorf("LAN requires a fixed port from 1 to 65535")
	}
	if host == "" {
		host = ip
	}
	if strings.ContainsAny(host, "/:@?# ") && net.ParseIP(host) == nil {
		return nil, fmt.Errorf("LAN hostname must be a DNS name or private IP")
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("load LAN TLS certificate and key: %w", err)
	}
	if err = cert.Leaf.VerifyHostname(host); err != nil {
		return nil, fmt.Errorf("LAN TLS certificate name: %w", err)
	}
	if now := time.Now(); now.Before(cert.Leaf.NotBefore) || now.After(cert.Leaf.NotAfter) {
		return nil, fmt.Errorf("LAN TLS certificate is outside its validity period")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listen on LAN: %w", err)
	}
	authority := net.JoinHostPort(strings.ToLower(host), port)
	lan := &lanAccess{now: time.Now, origin: "https://" + authority, host: authority, devices: make(map[string]*pairedDevice)}
	lan.server = &http.Server{
		Handler:           lan.remote(grader),
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second,
	}
	go func() {
		if err := lan.server.ServeTLS(listener, "", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("LAN listener stopped: %v", err)
			lan.stop()
		}
	}()
	return lan, nil
}

func sameOrigin(r *http.Request, origin string) bool {
	return r.Method == "GET" || r.Method == "HEAD" || r.Header.Get("Origin") == origin
}

func (l *lanAccess) prune(now time.Time) {
	for token, device := range l.devices {
		if !now.Before(device.Until) {
			delete(l.devices, token)
		}
	}
}

func (l *lanAccess) stop() {
	l.mu.Lock()
	l.stopped = true
	l.code = ""
	clear(l.devices)
	l.mu.Unlock()
	if l.server != nil {
		_ = l.server.Close()
	}
}

func (l *lanAccess) hostHandler(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/devices" {
			next.ServeHTTP(w, r)
			return
		}
		if !sameOrigin(r, "http://"+host) {
			http.Error(w, "Origin mismatch", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if l == nil {
			_ = hostDevicesPage.Execute(w, struct{ Enabled bool }{})
			return
		}
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if r.ParseForm() != nil {
				http.Error(w, "Invalid device action", 400)
				return
			}
			if r.PostForm.Get("action") == "stop" {
				l.stop()
			} else if err := l.manage(r.PostForm.Get("action"), r.PostForm.Get("id")); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			http.Redirect(w, r, "/devices", http.StatusSeeOther)
			return
		}
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		now := l.now()
		l.prune(now)
		activeCode := ""
		if now.Before(l.expiry) && l.remaining > 0 {
			activeCode = l.code
		}
		page := struct {
			Enabled       bool
			Address, Code string
			Devices       map[string]pairedDevice
		}{!l.stopped, l.origin, activeCode, map[string]pairedDevice{}}
		for _, device := range l.devices {
			page.Devices[device.ID] = *device
		}
		_ = hostDevicesPage.Execute(w, page)
	})
}

func (l *lanAccess) manage(action, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return fmt.Errorf("LAN is off")
	}
	now := l.now()
	l.prune(now)
	if action == "generate" {
		code, err := rand.Int(rand.Reader, big.NewInt(100000000))
		if err != nil {
			return err
		}
		l.code = fmt.Sprintf("%08d", code.Int64())
		l.expiry = now.Add(pairingWindow)
		l.remaining = 8
		return nil
	}
	for token, device := range l.devices {
		if device.ID != id {
			continue
		}
		switch action {
		case "approve":
			if device.Approved {
				return nil
			}
			device.Approved = true
			device.Until = now.Add(deviceTTL)
			return nil
		case "revoke":
			delete(l.devices, token)
			return nil
		}
	}
	return fmt.Errorf("Unknown or expired device")
}

func (l *lanAccess) join(code, name string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.prune(now)
	if l.stopped || l.code == "" || !now.Before(l.expiry) || l.remaining <= 0 {
		return "", fmt.Errorf("Ask the host for a new code")
	}
	l.remaining--
	if len(code) != 8 || subtle.ConstantTimeCompare([]byte(code), []byte(l.code)) != 1 {
		return "", fmt.Errorf("Code rejected")
	}
	if len(l.devices) >= 16 {
		return "", fmt.Errorf("Device limit reached. Ask the host to revoke an unused device")
	}
	l.code = ""
	token := rand.Text()
	l.devices[token] = &pairedDevice{ID: rand.Text(), Name: name, Until: now.Add(pairingWindow)}
	return token, nil
}

func (l *lanAccess) device(r *http.Request) (registered, approved bool, name string) {
	cookie, err := r.Cookie(pairingCookie)
	if err != nil {
		return false, false, ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return false, false, ""
	}
	l.prune(l.now())
	d := l.devices[cookie.Value]
	if d == nil {
		return false, false, ""
	}
	return true, d.Approved, d.Name
}

func (l *lanAccess) remote(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Host != l.host || !sameOrigin(r, l.origin) {
			http.Error(w, "Request rejected", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == "/pair" && r.Method == "POST" {
			l.handleJoin(w, r)
			return
		}
		registered, approved, deviceName := l.device(r)
		if r.URL.Path == "/pair" || (!approved && r.URL.Path == "/") {
			if approved {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = pairDevicePage.Execute(w, registered)
			return
		}
		if !approved || !allowedLANRequest(r) {
			http.Error(w, "Device or action not authorized", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, api.WithHistoryActor(r, "Paired device: "+deviceName))
	})
}

func (l *lanAccess) handleJoin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid pairing form", 400)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" || len(name) > 100 {
		http.Error(w, "Enter a device name up to 100 bytes", 400)
		return
	}
	token, err := l.join(r.PostForm.Get("code"), name)
	if err != nil {
		http.Error(w, err.Error(), 403)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: pairingCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/pair", http.StatusSeeOther)
}

func allowedLANRequest(r *http.Request) bool {
	path := r.URL.Path
	if r.Method == "GET" || r.Method == "HEAD" {
		if path == "/" || path == "/api/assignments" || strings.HasPrefix(path, "/fonts/") || strings.HasPrefix(path, "/viewer/") {
			return true
		}
	} else if r.Method == "POST" && path == "/api/select" {
		return true
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) < 5 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "assignments" || parts[3] == "" {
		return false
	}
	switch r.Method {
	case "GET", "HEAD":
		return len(parts) == 5 && parts[4] == "init" || len(parts) == 6 && (parts[4] == "pdf" || parts[4] == "student")
	case "POST":
		return len(parts) == 7 && parts[4] == "student" && (parts[6] == "submit" || parts[6] == "flag")
	}
	return false
}

var hostDevicesPage = template.Must(template.New("devices").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Devices</title>
<h1>Devices</h1>{{if .Enabled}}<p>Open <a href="{{.Address}}">{{.Address}}</a> on the device. Trust the configured certificate first.</p>
{{if .Code}}<p>Pairing code <strong>{{.Code}}</strong>. It expires after five minutes or one use.</p>{{end}}
<form method="post"><button name="action" value="generate">Generate one-time code</button></form>
<ul>{{range .Devices}}<li>{{.Name}} ? {{if .Approved}}Approved{{else}}Waiting{{end}}<form method="post">
<input type="hidden" name="id" value="{{.ID}}">{{if not .Approved}}<button name="action" value="approve">Approve</button>{{end}}
<button name="action" value="revoke">Revoke</button></form></li>{{else}}<li>No devices</li>{{end}}</ul>
<form method="post"><button name="action" value="stop">Turn off LAN</button></form><p><a href="/devices">Refresh device list</a></p>
{{else}}<p>LAN access is off. Start Grader with the LAN address and TLS options to enable it.</p>{{end}}
<p><a href="/">Back to assignments</a></p></html>`))

var pairDevicePage = template.Must(template.New("pair").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Pair device</title>
<h1>Pair with Grader</h1>{{if .}}<p>Ask the host to approve this device.</p><p><a href="/">Check approval</a></p>{{else}}
<form method="post" action="/pair"><p><label>Device name <input name="name" maxlength="100" required></label></p>
<p><label>Pairing code <input name="code" inputmode="numeric" pattern="[0-9]{8}" required autocomplete="off"></label></p><button>Request access</button></form>{{end}}</html>`))
