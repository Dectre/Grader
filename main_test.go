package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBusyPortFallsBackToLoopback(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	ln, err := listenLocal(occupied.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if !ln.Addr().(*net.TCPAddr).IP.IsLoopback() || ln.Addr().String() == occupied.Addr().String() {
		t.Fatal(ln.Addr())
	}
}

func TestExclusiveDataDirectory(t *testing.T) {
	dir := t.TempDir()
	lock, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockData(dir); err == nil {
		second.Close()
		t.Fatal("second writer allowed")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}

func TestLocalRequestBoundary(t *testing.T) {
	const host = "127.0.0.1:8111"
	handler := localHandler(host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{host, "http://" + host, 204}, {"other.invalid", "", 403}, {host, "https://other.invalid", 403},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/", nil)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Error(tc, w.Code)
		}
	}
}
