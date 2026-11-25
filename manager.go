package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type manager struct {
	shell string
	tmux  string

	mu       sync.Mutex
	sessions map[string]*session

	notifyMu  sync.Mutex
	notifySeq int64
	notifyLog []storedNotification
}

type storedNotification struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

func newManager(shell, tmux string) *manager {
	return &manager{shell: shell, tmux: tmux, sessions: make(map[string]*session)}
}

func (m *manager) create() (string, *session, error) {
	id := randomID()
	s := newSession(m.shell)
	if m.tmux != "" {
		s.tmux = m.tmux
		s.tmuxName = "ts-" + id
		if err := s.startTmux(); err != nil {
			return "", nil, err
		}
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return id, s, nil
}

func (m *manager) get(id string) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

func (m *manager) remove(id string) bool {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if ok {
		s.killTmux()
		s.close()
	}
	return ok
}

func (m *manager) ids() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (m *manager) refresh() {
	if m.tmux == "" {
		return
	}
	out, err := exec.Command(m.tmux, "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return
	}
	alive := make(map[string]bool)
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(name, "ts-") {
			alive[name] = true
		}
	}

	var gone []*session
	m.mu.Lock()
	for id, s := range m.sessions {
		if s.tmuxName != "" && !alive[s.tmuxName] {
			delete(m.sessions, id)
			gone = append(gone, s)
		}
	}
	for name := range alive {
		id := strings.TrimPrefix(name, "ts-")
		if id == "" || m.sessions[id] != nil {
			continue
		}
		s := newSession(m.shell)
		s.tmux = m.tmux
		s.tmuxName = name
		m.sessions[id] = s
	}
	m.mu.Unlock()

	for _, s := range gone {
		s.close()
	}
}

func (m *manager) closeAll() {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*session)
	m.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}

func (m *manager) broadcastNotify(title, body string) {
	m.notifyMu.Lock()
	m.notifySeq++
	entry := storedNotification{ID: m.notifySeq, Title: title, Body: body}
	m.notifyLog = append(m.notifyLog, entry)
	if len(m.notifyLog) > 50 {
		m.notifyLog = m.notifyLog[len(m.notifyLog)-50:]
	}
	m.notifyMu.Unlock()

	payload, err := json.Marshal(struct {
		Type  string `json:"type"`
		ID    int64  `json:"id"`
		Title string `json:"title"`
		Body  string `json:"body"`
	}{Type: "notify", ID: entry.ID, Title: title, Body: body})
	if err != nil {
		return
	}

	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.broadcastNotify(payload)
	}
}

func (m *manager) kickShare(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.kickShare(token)
	}
}

func (m *manager) notificationsSince(since int64) ([]storedNotification, int64) {
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()
	if since > m.notifySeq {
		since = 0
	}
	items := make([]storedNotification, 0, len(m.notifyLog))
	for _, entry := range m.notifyLog {
		if entry.ID > since {
			items = append(items, entry)
		}
	}
	return items, m.notifySeq
}

func (m *manager) handleNotifications(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	items, last := m.notificationsSince(since)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Notifications []storedNotification `json:"notifications"`
		Last          int64                `json:"last"`
	}{Notifications: items, Last: last})
}

func (m *manager) handleList(w http.ResponseWriter, r *http.Request, a *auth) {
	ident, _ := a.lookup(r)
	m.refresh()

	type item struct {
		ID string `json:"id"`
	}
	var ids []string
	if ident.readOnly {
		if m.get(ident.sessionID) != nil {
			ids = []string{ident.sessionID}
		}
	} else {
		ids = m.ids()
	}

	items := make([]item, 0, len(ids))
	for _, id := range ids {
		items = append(items, item{ID: id})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Sessions []item `json:"sessions"`
	}{Sessions: items})
}

func (m *manager) handleCreate(w http.ResponseWriter, r *http.Request, a *auth) {
	if ident, _ := a.lookup(r); ident.readOnly {
		http.Error(w, "read-only session", http.StatusForbidden)
		return
	}
	id, _, err := m.create()
	if err != nil {
		log.Printf("create session: %v", err)
		http.Error(w, "cannot create session", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		ID string `json:"id"`
	}{ID: id})
}

func (m *manager) handleDelete(w http.ResponseWriter, r *http.Request, a *auth) {
	if ident, _ := a.lookup(r); ident.readOnly {
		http.Error(w, "read-only session", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	if !m.remove(id) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	a.revokeShare(id)
	w.WriteHeader(http.StatusNoContent)
}

func requireAuth(a *auth, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func requireOwner(a *auth, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !a.owner(r) {
			http.Error(w, "read-only session", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
