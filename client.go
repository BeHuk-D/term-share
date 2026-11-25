package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 25 * time.Second
	maxMessage = 1 << 20

	frameOutput = 1

	defaultInterval = 16 * time.Millisecond
	minInterval     = 5 * time.Millisecond
	maxInterval     = 250 * time.Millisecond
	maxPending      = 2 << 20
	forceFlushSize  = 64 << 10
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 8192,
	CheckOrigin:     func(*http.Request) bool { return true },
}

type wsClient struct {
	conn *websocket.Conn
	done chan struct{}
	once sync.Once
	sess *session

	mu       sync.Mutex
	pending  []byte
	interval time.Duration
	flushCh  chan struct{}
	netCh    chan struct{}
}

type clientMsg struct {
	Type     string `json:"type"`
	Data     []byte `json:"data"`
	Cols     uint16 `json:"cols"`
	Rows     uint16 `json:"rows"`
	Interval int    `json:"interval"`
}

func newWSClient(conn *websocket.Conn, sess *session) *wsClient {
	return &wsClient{
		conn:     conn,
		done:     make(chan struct{}),
		sess:     sess,
		interval: defaultInterval,
		flushCh:  make(chan struct{}, 1),
		netCh:    make(chan struct{}, 1),
	}
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (c *wsClient) appendOutput(p []byte) bool {
	if len(p) == 0 {
		return true
	}
	c.mu.Lock()
	if len(c.pending)+len(p) > maxPending {
		c.mu.Unlock()
		return false
	}
	c.pending = append(c.pending, p...)
	force := len(c.pending) >= forceFlushSize
	c.mu.Unlock()
	if force {
		wake(c.flushCh)
	}
	return true
}

func (c *wsClient) requestFlush() {
	wake(c.flushCh)
}

func (c *wsClient) flush() error {
	c.mu.Lock()
	if len(c.pending) == 0 {
		c.mu.Unlock()
		return nil
	}
	payload := c.pending
	c.pending = nil
	c.mu.Unlock()

	msg := make([]byte, len(payload)+1)
	msg[0] = frameOutput
	copy(msg[1:], payload)
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return c.conn.WriteMessage(websocket.BinaryMessage, msg)
}

func (c *wsClient) setInterval(d time.Duration) {
	if d < minInterval {
		d = minInterval
	}
	if d > maxInterval {
		d = maxInterval
	}
	c.mu.Lock()
	c.interval = d
	c.mu.Unlock()
	wake(c.netCh)
}

func (c *wsClient) intervalNow() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.interval
}

func (c *wsClient) kill() {
	c.once.Do(func() { close(c.done) })
}

func serveWS(w http.ResponseWriter, r *http.Request, a *auth, m *manager) {
	if !a.authenticated(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	sess := m.get(r.URL.Query().Get("session"))
	if sess == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	client := newWSClient(conn, sess)
	cols, rows := querySize(r)
	sess.attach(client, cols, rows)
	go client.writePump()
	client.readPump()
}

func (c *wsClient) readPump() {
	defer func() {
		c.sess.detach(c)
		c.kill()
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessage)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg clientMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "input":
			c.sess.input(msg.Data)
		case "resize":
			c.sess.resize(msg.Cols, msg.Rows)
		case "net":
			c.setInterval(time.Duration(msg.Interval) * time.Millisecond)
		}
	}
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(c.intervalNow())
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	ping := time.NewTicker(pingPeriod)
	defer ping.Stop()

	for {
		select {
		case <-ticker.C:
			if err := c.flush(); err != nil {
				return
			}
		case <-c.flushCh:
			if err := c.flush(); err != nil {
				return
			}
		case <-c.netCh:
			ticker.Reset(c.intervalNow())
		case <-ping.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func querySize(r *http.Request) (uint16, uint16) {
	q := r.URL.Query()
	cols, errCols := strconv.ParseUint(q.Get("cols"), 10, 16)
	rows, errRows := strconv.ParseUint(q.Get("rows"), 10, 16)
	if errCols != nil || errRows != nil || cols < 2 || rows < 2 || cols > maxCols || rows > maxRows {
		return 0, 0
	}
	return uint16(cols), uint16(rows)
}
