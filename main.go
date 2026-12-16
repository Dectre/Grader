package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"grader/internal/api"
)

//go:embed index.html
//go:embed select.html
//go:embed fonts/*
var staticFS embed.FS

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func listenLocal(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid port %d", port)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err == nil || port == 0 {
		return ln, err
	}
	log.Printf("Cannot bind port %d (%v). Trying an available port.", port, err)
	return net.Listen("tcp4", "127.0.0.1:0")
}

func localHandler(host string, next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || protection.Check(r) != nil {
			http.Error(w, "Local access only", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
		next.ServeHTTP(w, r)
	})
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	port := flag.Int("port", 8080, "preferred loopback port (0 selects an available port)")
	noBrowser := flag.Bool("no-browser", false, "print the address without opening a browser")
	root := flag.String("data-dir", filepath.Dir(exe), "directory containing Assignments")
	flag.Parse()
	dir, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := lockData(dir)
	if err != nil {
		return fmt.Errorf("cannot lock %s (another instance or no write access): %w", dir, err)
	}
	defer lock.Close()
	if err = os.Chdir(dir); err != nil {
		return err
	}
	ln, err := listenLocal(*port)
	if err != nil {
		return err
	}
	defer ln.Close()
	host := ln.Addr().String()
	addr := "http://" + host
	server := http.Server{
		Handler:           localHandler(host, api.NewServer(staticFS)),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second,
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(ln) }()
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(addr + "/")
	if err != nil {
		return fmt.Errorf("startup check: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("startup check: %s", resp.Status)
	}
	fmt.Printf("Data directory: %s\nOpen %s\n", dir, addr)
	if !*noBrowser {
		openBrowser(addr)
	}
	return <-stopped
}

func openBrowser(url string) {
	var err error
	switch runtime.GOOS {
	case "linux":
		err = exec.Command("xdg-open", url).Start()
	case "windows":
		err = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		err = exec.Command("open", url).Start()
	}
	if err != nil {
		fmt.Println("Please open", url, "in your browser.")
	}
}
