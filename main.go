package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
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
	tmux  bool
	menu  bool
	serve bool
}

func main() {
	var cfg config
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:7681", "listen address")
	flag.StringVar(&cfg.shell, "shell", loginShell(), "shell command to run")
	flag.StringVar(&cfg.token, "token", "", "access token (default: $TERM_SHARE_TOKEN or generated)")
	flag.BoolVar(&cfg.tmux, "tmux", true, "run shells inside tmux so sessions survive restarts")
	flag.BoolVar(&cfg.menu, "menu", false, "show the interactive menu")
	flag.BoolVar(&cfg.serve, "serve", false, "run the server")
	flag.Parse()

	if cfg.menu || (!cfg.serve && flag.NFlag() == 0 && flag.NArg() == 0 && isTerminal(os.Stdin) && isTerminal(os.Stdout)) {
		if err := runMenu(cfg); err != nil {
			log.Fatalf("menu: %v", err)
		}
		return
	}

	runServer(cfg)
}

func runServer(cfg config) {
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

	tmuxPath := ""
	if cfg.tmux {
		if path, err := exec.LookPath("tmux"); err == nil {
			tmuxPath = path
			log.Printf("tmux: %s", path)
		} else {
			log.Printf("tmux not found; sessions will not survive restarts")
		}
	}

	sessions := newManager(cfg.shell, tmuxPath)
	defer sessions.closeAll()
	log.Printf("shell: %s", cfg.shell)

	a := newAuth(token)

	var uploads *uploadHandler
	var push *pushService
	if dir, err := configDir(); err == nil {
		if uploads, err = newUploadHandler(filepath.Join(dir, "uploads")); err != nil {
			log.Printf("uploads disabled: %v", err)
		}
		if push, err = newPushService(dir); err != nil {
			log.Printf("web push disabled: %v", err)
		}
	} else {
		log.Printf("config dir unavailable: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           securityHeaders(newHandler(a, sessions, uploads, push)),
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

func newHandler(a *auth, sessions *manager, uploads *uploadHandler, push *pushService) http.Handler {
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
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, sub, "sw.js")
	})
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, sub, "manifest.webmanifest")
	})
	mux.HandleFunc("GET /api/session", a.handleSessionCheck)
	mux.HandleFunc("POST /api/login", a.handleLogin)
	mux.HandleFunc("POST /api/logout", a.handleLogout)
	mux.HandleFunc("GET /api/sessions", requireAuth(a, func(w http.ResponseWriter, r *http.Request) {
		sessions.handleList(w, r, a)
	}))
	mux.HandleFunc("POST /api/sessions", requireOwner(a, func(w http.ResponseWriter, r *http.Request) {
		sessions.handleCreate(w, r, a)
	}))
	mux.HandleFunc("DELETE /api/sessions/{id}", requireOwner(a, func(w http.ResponseWriter, r *http.Request) {
		sessions.handleDelete(w, r, a)
	}))
	mux.HandleFunc("POST /api/sessions/{id}/share", requireOwner(a, func(w http.ResponseWriter, r *http.Request) {
		handleShare(w, r, a, sessions)
	}))
	mux.HandleFunc("DELETE /api/sessions/{id}/share", requireOwner(a, func(w http.ResponseWriter, r *http.Request) {
		handleUnshare(w, r, a, sessions)
	}))
	mux.HandleFunc("POST /api/upload", requireOwner(a, func(w http.ResponseWriter, r *http.Request) {
		if uploads == nil {
			http.Error(w, "uploads unavailable", http.StatusServiceUnavailable)
			return
		}
		uploads.handle(w, r)
	}))
	mux.HandleFunc("POST /api/link", requireOwner(a, a.handleLink))
	mux.HandleFunc("GET /api/notifications", requireOwner(a, sessions.handleNotifications))
	mux.HandleFunc("POST /api/notify", notifyHandler(a, sessions, push))
	mux.HandleFunc("GET /api/push/key", requireOwner(a, push.handleKey))
	mux.HandleFunc("POST /api/push/subscribe", requireOwner(a, push.handleSubscribe))
	mux.HandleFunc("POST /api/push/unsubscribe", requireOwner(a, push.handleUnsubscribe))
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

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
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
