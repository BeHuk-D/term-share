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
	linkTTL       = 5 * time.Minute
	loginWindow   = 5 * time.Minute
	maxLoginFails = 10
)

type auth struct {
	tokenHash [32]byte

	mu       sync.Mutex
	sessions map[string]authSession
	fails    map[string]*failState
	links    map[string]time.Time
	shares   map[string]string
}

type authSession struct {
	expiry    time.Time
	readOnly  bool
	sessionID string
	share     string
}

type failState struct {
	count int
	since time.Time
}

type loginRequest struct {
	Token string `json:"token"`
	Code  string `json:"code"`
	Share string `json:"share"`
}

func newAuth(token string) *auth {
	return &auth{
		tokenHash: sha256.Sum256([]byte(token)),
		sessions:  make(map[string]authSession),
		fails:     make(map[string]*failState),
		links:     make(map[string]time.Time),
		shares:    make(map[string]string),
	}
}

func (a *auth) lookup(r *http.Request) (authSession, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return authSession{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	sess, ok := a.sessions[cookie.Value]
	if !ok {
		return authSession{}, false
	}
	if time.Now().After(sess.expiry) {
		delete(a.sessions, cookie.Value)
		return authSession{}, false
	}
	return sess, true
}

func (a *auth) authenticated(r *http.Request) bool {
	_, ok := a.lookup(r)
	return ok
}

func (a *auth) owner(r *http.Request) bool {
	sess, ok := a.lookup(r)
	return ok && !sess.readOnly
}

func (a *auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(r)
	if !a.allowAttempt(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}

	var body loginRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		a.recordFailure(ip)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	sess, ok := a.checkCredentials(body)
	if !ok {
		a.recordFailure(ip)
		time.Sleep(250 * time.Millisecond)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	id := randomID()
	now := time.Now()
	sess.expiry = now.Add(sessionTTL)
	a.mu.Lock()
	for key, entry := range a.sessions {
		if now.After(entry.expiry) {
			delete(a.sessions, key)
		}
	}
	for key, expiry := range a.links {
		if now.After(expiry) {
			delete(a.links, key)
		}
	}
	a.sessions[id] = sess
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

func (a *auth) checkCredentials(body loginRequest) (authSession, bool) {
	if body.Token != "" {
		sum := sha256.Sum256([]byte(body.Token))
		if subtle.ConstantTimeCompare(sum[:], a.tokenHash[:]) == 1 {
			return authSession{}, true
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if body.Code != "" {
		expiry, ok := a.links[body.Code]
		if ok && time.Now().Before(expiry) {
			delete(a.links, body.Code)
			return authSession{}, true
		}
	}
	if body.Share != "" {
		if sessionID, ok := a.shares[body.Share]; ok {
			return authSession{readOnly: true, sessionID: sessionID, share: body.Share}, true
		}
	}
	return authSession{}, false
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
	sess, ok := a.lookup(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		ReadOnly bool   `json:"readOnly"`
		Session  string `json:"session,omitempty"`
	}{ReadOnly: sess.readOnly, Session: sess.sessionID})
}

func (a *auth) handleLink(w http.ResponseWriter, _ *http.Request) {
	code := randomID()[:12]
	now := time.Now()
	a.mu.Lock()
	for key, expiry := range a.links {
		if now.After(expiry) {
			delete(a.links, key)
		}
	}
	a.links[code] = now.Add(linkTTL)
	a.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Code string `json:"code"`
		TTL  int    `json:"ttl"`
	}{Code: code, TTL: int(linkTTL.Seconds())})
}

func (a *auth) createShare(sessionID string) (string, []string) {
	token := randomID()
	a.mu.Lock()
	var replaced []string
	for key, id := range a.shares {
		if id == sessionID {
			delete(a.shares, key)
			a.dropShareLocked(key)
			replaced = append(replaced, key)
		}
	}
	a.shares[token] = sessionID
	a.mu.Unlock()
	return token, replaced
}

func (a *auth) revokeShare(sessionID string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var revoked []string
	for key, id := range a.shares {
		if id == sessionID {
			delete(a.shares, key)
			a.dropShareLocked(key)
			revoked = append(revoked, key)
		}
	}
	return revoked
}

func (a *auth) dropShareLocked(token string) {
	for key, sess := range a.sessions {
		if sess.share == token {
			delete(a.sessions, key)
		}
	}
}

func (a *auth) authorizedNotifier(r *http.Request) bool {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		sum := sha256.Sum256([]byte(token))
		return subtle.ConstantTimeCompare(sum[:], a.tokenHash[:]) == 1
	}
	return a.owner(r)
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
