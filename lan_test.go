package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestLAN(now func() time.Time) *lanAccess {
	return &lanAccess{now: now, devices: make(map[string]*pairedDevice)}
}

func TestLANPairingLifecycle(t *testing.T) {
	now := time.Now()
	lan := newTestLAN(func() time.Time { return now })
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	tls := httptest.NewUnstartedServer(lan.remote(next))
	lan.host = tls.Listener.Addr().String()
	lan.origin = "https://" + lan.host
	tls.StartTLS()
	defer tls.Close()
	client := tls.Client()
	client.Jar, _ = cookiejar.New(nil)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request := func(method, path, origin, form string, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, tls.URL+path, strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d", method, path, res.StatusCode, want)
		}
		return string(body)
	}
	if err := lan.manage("generate", ""); err != nil {
		t.Fatal(err)
	}
	code := lan.code
	form := url.Values{"name": {"Test tablet"}, "code": {code}}.Encode()
	request("GET", "/api/assignments", "", "", 403)
	request("POST", "/pair", "https://wrong.invalid", form, 403)
	request("POST", "/pair", tls.URL, form, 303)
	if !strings.Contains(request("GET", "/pair", "", "", 200), "approve") {
		t.Fatal("missing pending confirmation")
	}
	request("GET", "/api/assignments", "", "", 403)
	request("POST", "/pair", tls.URL, form, 403)
	var id string
	for _, d := range lan.devices {
		id = d.ID
	}
	if err := lan.manage("approve", id); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/assignments", "", "", 204)
	request("GET", "/api/v1/assignments/HW9/pdf/0003", "", "", 204)
	request("POST", "/api/v1/assignments/HW9/student/0003/submit", tls.URL, "", 204)
	request("POST", "/api/v1/assignments/HW9/student/0003/submit", "", "", 403)
	request("POST", "/api/assignment/HW9/delete", tls.URL, "", 403)
	request("GET", "/devices", "", "", 403)
	if err := lan.manage("revoke", id); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/assignments", "", "", 403)
	lan.stop()
	request("GET", "/api/assignments", "", "", 403)
	local := localHandler("127.0.0.1:8080", lan.hostHandler("127.0.0.1:8080", next))
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil)
	w := httptest.NewRecorder()
	local.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal("local handler stopped with LAN")
	}
}

func TestLANCodeAttemptsAndExpiry(t *testing.T) {
	now := time.Now()
	lan := newTestLAN(func() time.Time { return now })
	for _, mode := range []string{"expiry", "attempts", "restart", "device expiry"} {
		t.Run(mode, func(t *testing.T) {
			if err := lan.manage("generate", ""); err != nil {
				t.Fatal(err)
			}
			active := lan.code
			target := lan
			switch mode {
			case "expiry":
				now = now.Add(pairingWindow)
			case "attempts":
				other := "00000000"
				if other == active {
					other = "11111111"
				}
				for i := range 8 {
					if _, err := lan.join(other, "test"); err == nil {
						t.Fatal("accepted invalid code", i)
					}
				}
			case "restart":
				target = newTestLAN(func() time.Time { return now })
			case "device expiry":
				if _, err := lan.join(active, "test"); err != nil {
					t.Fatal(err)
				}
				var id string
				for _, d := range lan.devices {
					id = d.ID
				}
				now = now.Add(pairingWindow)
				if err := lan.manage("approve", id); err == nil {
					t.Fatal("approved expired device")
				}
			}
			if _, err := target.join(active, fmt.Sprintf("test %s", mode)); err == nil {
				t.Fatal("accepted expired, exhausted or obsolete code")
			}
		})
	}
}
