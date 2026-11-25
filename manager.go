package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"sync"
)

type manager struct {
	shell string

	mu       sync.Mutex
	sessions map[string]*session
}

func newManager(shell string) *manager {
	return &manager{shell: shell, sessions: make(map[string]*session)}
}

func (m *manager) create() (string, *session) {
	s := newSession(m.shell)
	id := randomID()
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return id, s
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

func (m *manager) handleList(w http.ResponseWriter, _ *http.Request) {
	type item struct {
		ID string `json:"id"`
	}
	ids := m.ids()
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

func (m *manager) handleCreate(w http.ResponseWriter, _ *http.Request) {
	id, _ := m.create()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		ID string `json:"id"`
	}{ID: id})
}

func (m *manager) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !m.remove(r.PathValue("id")) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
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
