package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	ringSize = 256 * 1024
	maxCols  = 1000
	maxRows  = 500
)

type ring struct {
	data  []byte
	start int
	size  int
}

func newRing(n int) *ring {
	return &ring{data: make([]byte, n)}
}

func (r *ring) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	if len(p) >= len(r.data) {
		copy(r.data, p[len(p)-len(r.data):])
		r.start = 0
		r.size = len(r.data)
		return
	}
	end := (r.start + r.size) % len(r.data)
	n := copy(r.data[end:], p)
	if n < len(p) {
		copy(r.data, p[n:])
	}
	r.size += len(p)
	if r.size > len(r.data) {
		r.start = (r.start + r.size - len(r.data)) % len(r.data)
		r.size = len(r.data)
	}
}

func (r *ring) Snapshot() []byte {
	out := make([]byte, r.size)
	n := copy(out, r.data[r.start:])
	copy(out[n:], r.data[:r.size-n])
	return out
}

type session struct {
	shell    string
	tmux     string
	tmuxName string
	cols     uint16
	rows     uint16

	mu      sync.Mutex
	inMu    sync.Mutex
	cmd     *exec.Cmd
	ptmx    *os.File
	buf     *ring
	clients map[*wsClient]struct{}
	started bool
	closed  bool
}

func newSession(shell string) *session {
	return &session{
		shell:   shell,
		cols:    80,
		rows:    24,
		buf:     newRing(ringSize),
		clients: make(map[*wsClient]struct{}),
	}
}

func (s *session) start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawnLocked()
}

func (s *session) spawnLocked() error {
	var cmd *exec.Cmd
	if s.tmuxName != "" {
		cmd = exec.Command(s.tmux, "attach-session", "-t", s.tmuxName)
	} else {
		cmd = exec.Command(s.shell)
	}
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: s.cols, Rows: s.rows})
	if err != nil {
		return err
	}
	s.cmd = cmd
	s.ptmx = ptmx
	s.started = true
	go s.readLoop(ptmx)
	go s.waitLoop(cmd)
	return nil
}

func (s *session) readLoop(ptmx *os.File) {
	buf := make([]byte, 32*1024)
	for {
		n, err := ptmx.Read(buf)
		if n > 0 {
			s.output(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			return
		}
	}
}

func (s *session) output(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.outputLocked(p)
}

func (s *session) outputLocked(p []byte) {
	s.buf.Write(p)
	for c := range s.clients {
		if !c.appendOutput(p) {
			c.kill()
		}
	}
}

func (s *session) waitLoop(cmd *exec.Cmd) {
	err := cmd.Wait()
	code := -1
	if err == nil {
		code = 0
	} else if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	}

	s.mu.Lock()
	if s.closed || s.cmd != cmd {
		s.mu.Unlock()
		return
	}
	s.cmd = nil
	s.ptmx = nil

	if s.tmuxName != "" {
		alive := s.tmuxAlive()
		s.started = false
		if !alive {
			s.closed = true
			s.outputLocked([]byte("\r\n\x1b[33m[term-share] tmux session ended\x1b[0m\r\n"))
		} else {
			s.outputLocked([]byte("\r\n\x1b[33m[term-share] detached from tmux, reattaching...\x1b[0m\r\n"))
		}
		clients := make([]*wsClient, 0, len(s.clients))
		for c := range s.clients {
			clients = append(clients, c)
		}
		s.clients = make(map[*wsClient]struct{})
		s.mu.Unlock()
		for _, c := range clients {
			c.kill()
		}
		return
	}

	s.outputLocked([]byte(fmt.Sprintf("\r\n\x1b[33m[term-share] shell exited (code %d), restarting...\x1b[0m\r\n", code)))
	s.mu.Unlock()

	for {
		time.Sleep(500 * time.Millisecond)
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		err := s.spawnLocked()
		s.mu.Unlock()
		if err == nil {
			return
		}
		log.Printf("restart shell: %v", err)
	}
}

func (s *session) attach(c *wsClient, cols, rows uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		c.kill()
		return
	}
	if cols >= 2 && rows >= 2 {
		s.cols = cols
		s.rows = rows
		if s.ptmx != nil {
			_ = pty.Setsize(s.ptmx, &pty.Winsize{Cols: cols, Rows: rows})
		}
	}
	if !s.started {
		if err := s.spawnLocked(); err != nil {
			log.Printf("start shell: %v", err)
			c.kill()
			return
		}
	}
	s.clients[c] = struct{}{}

	snapshot := s.buf.Snapshot()
	if !c.appendOutput([]byte("\x1bc")) || !c.appendOutput(snapshot) {
		delete(s.clients, c)
		c.kill()
		return
	}
	c.requestFlush()
}

func (s *session) resize(cols, rows uint16) {
	if cols < 2 || rows < 2 || cols > maxCols || rows > maxRows {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cols = cols
	s.rows = rows
	if s.ptmx != nil {
		_ = pty.Setsize(s.ptmx, &pty.Winsize{Cols: cols, Rows: rows})
	}
}

func (s *session) input(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	ptmx := s.ptmx
	s.mu.Unlock()
	if ptmx == nil {
		return
	}
	s.inMu.Lock()
	defer s.inMu.Unlock()
	_, _ = ptmx.Write(p)
}

func (s *session) detach(c *wsClient) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}

func (s *session) broadcastNotify(payload []byte) {
	s.mu.Lock()
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	for _, c := range clients {
		c.notify(payload)
	}
}

func (s *session) kickShare(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	var clients []*wsClient
	for c := range s.clients {
		if c.share == token {
			delete(s.clients, c)
			clients = append(clients, c)
		}
	}
	s.mu.Unlock()
	for _, c := range clients {
		c.kill()
	}
}

func (s *session) startTmux() error {
	cmd := exec.Command(s.tmux, "new-session", "-d", "-s", s.tmuxName, "-x", "80", "-y", "24", s.shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tmux new-session: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *session) tmuxAlive() bool {
	if s.tmuxName == "" {
		return false
	}
	return exec.Command(s.tmux, "has-session", "-t", s.tmuxName).Run() == nil
}

func (s *session) killTmux() {
	if s.tmuxName == "" {
		return
	}
	_ = exec.Command(s.tmux, "kill-session", "-t", s.tmuxName).Run()
}

func (s *session) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	ptmx := s.ptmx
	cmd := s.cmd
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.clients = make(map[*wsClient]struct{})
	s.ptmx = nil
	s.cmd = nil
	s.mu.Unlock()

	for _, c := range clients {
		c.kill()
	}
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if ptmx != nil {
		_ = ptmx.Close()
	}
}
