package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

type vapidKeys struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

type pushService struct {
	dir  string
	keys vapidKeys

	mu   sync.Mutex
	subs []webpush.Subscription
}

func newPushService(dir string) (*pushService, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := &pushService{dir: dir}

	data, err := os.ReadFile(filepath.Join(dir, "vapid.json"))
	if err == nil {
		if err := json.Unmarshal(data, &p.keys); err != nil {
			return nil, err
		}
	}
	if p.keys.Public == "" || p.keys.Private == "" {
		private, public, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		p.keys = vapidKeys{Public: public, Private: private}
		if err := writeJSON(filepath.Join(dir, "vapid.json"), p.keys); err != nil {
			return nil, err
		}
	}

	data, err = os.ReadFile(filepath.Join(dir, "push.json"))
	if err == nil {
		_ = json.Unmarshal(data, &p.subs)
	}
	return p, nil
}

func (p *pushService) publicKey() string {
	if p == nil {
		return ""
	}
	return p.keys.Public
}

func (p *pushService) subscribe(sub webpush.Subscription) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, existing := range p.subs {
		if existing.Endpoint == sub.Endpoint {
			p.subs[i] = sub
			return p.saveLocked()
		}
	}
	p.subs = append(p.subs, sub)
	return p.saveLocked()
}

func (p *pushService) unsubscribe(endpoint string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	filtered := p.subs[:0]
	for _, sub := range p.subs {
		if sub.Endpoint != endpoint {
			filtered = append(filtered, sub)
		}
	}
	p.subs = filtered
	return p.saveLocked()
}

func (p *pushService) saveLocked() error {
	return writeJSON(filepath.Join(p.dir, "push.json"), p.subs)
}

func (p *pushService) send(title, body string) {
	if p == nil {
		return
	}
	go p.deliver(title, body)
}

func (p *pushService) deliver(title, body string) {
	payload, err := json.Marshal(struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{Title: title, Body: body})
	if err != nil {
		return
	}

	p.mu.Lock()
	subs := append([]webpush.Subscription(nil), p.subs...)
	p.mu.Unlock()

	var dead []string
	for _, sub := range subs {
		res, err := webpush.SendNotification(payload, &sub, &webpush.Options{
			Subscriber:      "mailto:term-share@localhost",
			VAPIDPublicKey:  p.keys.Public,
			VAPIDPrivateKey: p.keys.Private,
			TTL:             3600,
			HTTPClient:      &http.Client{Timeout: 10 * time.Second},
		})
		if err != nil {
			log.Printf("push: %v", err)
			continue
		}
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
			dead = append(dead, sub.Endpoint)
		}
	}

	if len(dead) == 0 {
		return
	}
	p.mu.Lock()
	filtered := p.subs[:0]
	for _, sub := range p.subs {
		skip := false
		for _, endpoint := range dead {
			if sub.Endpoint == endpoint {
				skip = true
				break
			}
		}
		if !skip {
			filtered = append(filtered, sub)
		}
	}
	p.subs = filtered
	_ = p.saveLocked()
	p.mu.Unlock()
}

func (p *pushService) handleKey(w http.ResponseWriter, _ *http.Request) {
	if p == nil {
		http.Error(w, "push unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Key string `json:"key"`
	}{Key: p.keys.Public})
}

func (p *pushService) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	if p == nil {
		http.Error(w, "push unavailable", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var sub webpush.Subscription
	if err := json.NewDecoder(r.Body).Decode(&sub); err != nil {
		http.Error(w, "bad subscription", http.StatusBadRequest)
		return
	}
	if sub.Endpoint == "" || sub.Keys.P256dh == "" || sub.Keys.Auth == "" {
		http.Error(w, "bad subscription", http.StatusBadRequest)
		return
	}
	if err := p.subscribe(sub); err != nil {
		http.Error(w, "cannot store subscription", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *pushService) handleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if p == nil {
		http.Error(w, "push unavailable", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Endpoint == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := p.unsubscribe(body.Endpoint); err != nil {
		http.Error(w, "cannot store subscription", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
