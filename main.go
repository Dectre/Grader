package main

import (
	"context"
	"embed"
	"encoding/json"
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
	"grader/internal/manager"
)

//go:embed index.html
//go:embed select.html
//go:embed fonts/*
//go:embed viewer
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
	lanAddress := flag.String("lan-address", "", "enable LAN on a specific private IP and port")
	lanHost := flag.String("lan-host", "", "DNS name in the TLS certificate (defaults to the LAN IP)")
	lanCert := flag.String("lan-cert", "", "path to the LAN TLS certificate chain")
	lanKey := flag.String("lan-key", "", "path to the LAN TLS private key")
	sqliteAction := flag.String("sqlite", "", "assignment storage migration: preview, apply or rollback")
	assignment := flag.String("assignment", "", "assignment name or ID for -sqlite")
	oauthClient := flag.String("sheets-oauth-client", "", "optional Google Desktop OAuth client configuration")
	sheetsKey := flag.String("sheets-key", "", "Google service account JSON key for optional Sheets sync")
	graderName := flag.String("grader-name", "Local host", "editor label for local grade history")
	flag.Parse()
	if *lanAddress != "" && (*lanCert == "" || *lanKey == "") {
		return fmt.Errorf("LAN requires -lan-cert and -lan-key")
	}
	if *oauthClient == "" {
		candidate := filepath.Join(filepath.Dir(exe), "google-oauth-client.json")
		if _, err := os.Lstat(candidate); err == nil {
			*oauthClient = candidate
		}
	}
	for _, p := range []*string{lanCert, lanKey, sheetsKey, oauthClient} {
		if *p != "" {
			resolved, err := filepath.Abs(*p)
			if err != nil {
				return err
			}
			*p = resolved
		}
	}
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
	if *sqliteAction != "" {
		report, err := manager.MigrateSQLite(*sqliteAction, *assignment)
		if report.Assignment != "" {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if printErr := encoder.Encode(report); printErr != nil {
				return printErr
			}
		}
		return err
	}
	ln, err := listenLocal(*port)
	if err != nil {
		return err
	}
	defer ln.Close()
	host := ln.Addr().String()
	addr := "http://" + host
	grader := api.NewServer(staticFS)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	grader.StartSheets(ctx, *sheetsKey, *oauthClient)
	var lan *lanAccess
	if *lanAddress != "" {
		lan, err = startLAN(*lanAddress, *lanHost, *lanCert, *lanKey, grader)
		if err != nil {
			return err
		}
		defer lan.stop()
		fmt.Printf("LAN address: %s\n", lan.origin)
	}
	server := http.Server{
		Handler: localHandler(host, lan.hostHandler(host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			grader.ServeHTTP(w, api.WithHistoryActor(r, *graderName))
		}))),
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
