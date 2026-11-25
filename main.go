package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed static
var staticFS embed.FS

type config struct {
	addr  string
	shell string
	token string
}

func main() {
	var cfg config
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:7681", "listen address")
	flag.StringVar(&cfg.shell, "shell", loginShell(), "shell command to run")
	flag.StringVar(&cfg.token, "token", "", "access token (default: $TERM_SHARE_TOKEN or generated)")
	flag.Parse()

	token, tokenPath, generated, err := resolveToken(cfg.token)
	if err != nil {
		log.Fatalf("token: %v", err)
	}
	if len(token) < 16 {
		log.Printf("warning: access token is shorter than 16 characters")
	}
	if generated {
		log.Printf("generated access token: %s", token)
	}
	if tokenPath != "" {
		log.Printf("access token file: %s", tokenPath)
	}

	sessions := newManager(cfg.shell)
	defer sessions.closeAll()
	log.Printf("shell: %s", cfg.shell)

	a := newAuth(token)

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           securityHeaders(newHandler(a, sessions)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("listening on http://%s", cfg.addr)
		log.Printf("expose it with: cloudflared tunnel --url http://%s", cfg.addr)
		errCh <- srv.ListenAndServe()
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	case <-stop:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func newHandler(a *auth, sessions *manager) http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		servePage(w, r, sub, "index.html")
	})
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if a.authenticated(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		servePage(w, r, sub, "login.html")
	})
	mux.HandleFunc("GET /api/session", a.handleSessionCheck)
	mux.HandleFunc("POST /api/login", a.handleLogin)
	mux.HandleFunc("POST /api/logout", a.handleLogout)
	mux.HandleFunc("GET /api/sessions", requireAuth(a, sessions.handleList))
	mux.HandleFunc("POST /api/sessions", requireAuth(a, sessions.handleCreate))
	mux.HandleFunc("DELETE /api/sessions/{id}", requireAuth(a, sessions.handleDelete))
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		serveWS(w, r, a, sessions)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", noCache(http.FileServerFS(sub))))
	return mux
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func servePage(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFileFS(w, r, fsys, name)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self' ws: wss:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func loginShell() string {
	if shell := passwdShell(strconv.Itoa(os.Getuid())); shell != "" {
		return shell
	}
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/bash"
}

func passwdShell(uid string) string {
	return shellFromPasswd("/etc/passwd", uid)
}

func shellFromPasswd(path, uid string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 7 || fields[2] != uid {
			continue
		}
		shell := fields[6]
		if shell == "" {
			return ""
		}
		if _, err := os.Stat(shell); err != nil {
			return ""
		}
		return shell
	}
	return ""
}
