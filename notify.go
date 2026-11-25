package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

func handleShare(w http.ResponseWriter, r *http.Request, a *auth, m *manager) {
	id := r.PathValue("id")
	if m.get(id) == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	token, replaced := a.createShare(id)
	for _, old := range replaced {
		m.kickShare(old)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Token string `json:"token"`
	}{Token: token})
}

func handleUnshare(w http.ResponseWriter, r *http.Request, a *auth, m *manager) {
	for _, token := range a.revokeShare(r.PathValue("id")) {
		m.kickShare(token)
	}
	w.WriteHeader(http.StatusNoContent)
}

func notifyHandler(a *auth, m *manager, p *pushService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizedNotifier(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var body struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		title := trimLimit(body.Title, 120)
		if title == "" {
			title = "term-share"
		}
		text := trimLimit(body.Body, 2000)

		m.broadcastNotify(title, text)
		p.send(title, text)
		w.WriteHeader(http.StatusNoContent)
	}
}

func trimLimit(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}
