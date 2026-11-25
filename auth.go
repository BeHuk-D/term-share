package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "ts_session"
	sessionTTL    = 30 * 24 * time.Hour
	loginWindow   = 5 * time.Minute
	maxLoginFails = 10
)

type auth struct {
	tokenHash [32]byte

	mu       sync.Mutex
	sessions map[string]time.Time
	fails    map[string]*failState
}

type failState struct {
	count int
	since time.Time
}

func newAuth(token string) *auth {
	return &auth{
		tokenHash: sha256.Sum256([]byte(token)),
		sessions:  make(map[string]time.Time),
		fails:     make(map[string]*failState),
	}
}

func (a *auth) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	expiry, ok := a.sessions[cookie.Value]
	if !ok {
		return false
	}
	if time.Now().After(expiry) {
		delete(a.sessions, cookie.Value)
		return false
	}
	return true
}

func (a *auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(r)
	if !a.allowAttempt(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}

	var body struct {
		Token string `json:"token"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		a.recordFailure(ip)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	sum := sha256.Sum256([]byte(body.Token))
	if subtle.ConstantTimeCompare(sum[:], a.tokenHash[:]) != 1 {
		a.recordFailure(ip)
		time.Sleep(250 * time.Millisecond)
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	id := randomID()
	now := time.Now()
	a.mu.Lock()
	for key, expiry := range a.sessions {
		if now.After(expiry) {
			delete(a.sessions, key)
		}
	}
	a.sessions[id] = now.Add(sessionTTL)
	delete(a.fails, ip)
	a.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (a *auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, cookie.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (a *auth) handleSessionCheck(w http.ResponseWriter, r *http.Request) {
	if a.authenticated(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func (a *auth) allowAttempt(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.fails[ip]
	if !ok {
		return true
	}
	if time.Since(state.since) > loginWindow {
		delete(a.fails, ip)
		return true
	}
	return state.count < maxLoginFails
}

func (a *auth) recordFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.fails[ip]
	if !ok || time.Since(state.since) > loginWindow {
		a.fails[ip] = &failState{count: 1, since: time.Now()}
		return
	}
	state.count++
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func randomID() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}
