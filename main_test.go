package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const testToken = "test-token-0123456789"

func newTestServer(t *testing.T) (*httptest.Server, *manager) {
	t.Helper()
	m := newManager("/bin/bash")
	t.Cleanup(m.closeAll)
	srv := httptest.NewServer(securityHeaders(newHandler(newAuth(testToken), m)))
	t.Cleanup(srv.Close)
	return srv, m
}

func login(t *testing.T, srv *httptest.Server, token string) (*http.Cookie, int) {
	t.Helper()
	body := strings.NewReader(fmt.Sprintf(`{"token":%q}`, token))
	res, err := http.Post(srv.URL+"/api/login", "application/json", body)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer res.Body.Close()
	for _, cookie := range res.Cookies() {
		if cookie.Name == sessionCookie {
			return cookie, res.StatusCode
		}
	}
	return nil, res.StatusCode
}

func createSession(t *testing.T, srv *httptest.Server, cookie *http.Cookie) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create session: status = %d, want %d", res.StatusCode, http.StatusCreated)
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if body.ID == "" {
		t.Fatal("create session: empty id")
	}
	return body.ID
}

func listSessions(t *testing.T, srv *httptest.Server, cookie *http.Cookie) []string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list sessions: status = %d, want %d", res.StatusCode, http.StatusOK)
	}
	var body struct {
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	ids := make([]string, 0, len(body.Sessions))
	for _, item := range body.Sessions {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestLoginAndPages(t *testing.T) {
	srv, _ := newTestServer(t)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	res, err := noRedirect.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("index without cookie: status = %d, want %d", res.StatusCode, http.StatusSeeOther)
	}
	if location := res.Header.Get("Location"); location != "/login" {
		t.Fatalf("redirect location = %q, want /login", location)
	}

	if _, status := login(t, srv, "wrong-token-0000000"); status != http.StatusUnauthorized {
		t.Fatalf("wrong token: status = %d, want %d", status, http.StatusUnauthorized)
	}

	cookie, status := login(t, srv, testToken)
	if status != http.StatusNoContent {
		t.Fatalf("login: status = %d, want %d", status, http.StatusNoContent)
	}
	if cookie == nil {
		t.Fatal("login: session cookie missing")
	}
	if !cookie.HttpOnly {
		t.Fatal("login: cookie is not HttpOnly")
	}

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err = noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("index with cookie: status = %d, want %d", res.StatusCode, http.StatusOK)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{`id="tabs"`, `id="panes"`, `/static/app.js`} {
		if !strings.Contains(string(body), needle) {
			t.Fatalf("index page does not contain %s", needle)
		}
	}

	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/api/session", nil)
	res, err = noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session check without cookie: status = %d", res.StatusCode)
	}
	req.AddCookie(cookie)
	res, err = noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("session check with cookie: status = %d", res.StatusCode)
	}
}

func TestSessionsAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	if cookie == nil {
		t.Fatal("login failed")
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("list without cookie: status = %d, want %d", res.StatusCode, http.StatusUnauthorized)
	}

	if ids := listSessions(t, srv, cookie); len(ids) != 0 {
		t.Fatalf("initial sessions = %v, want none", ids)
	}

	id := createSession(t, srv, cookie)
	ids := listSessions(t, srv, cookie)
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("sessions = %v, want [%s]", ids, id)
	}

	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+url.PathEscape(id), nil)
	req.AddCookie(cookie)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want %d", res.StatusCode, http.StatusNoContent)
	}

	if ids := listSessions(t, srv, cookie); len(ids) != 0 {
		t.Fatalf("sessions after delete = %v, want none", ids)
	}

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?session=" + url.QueryEscape(id) + "&cols=100&rows=30"
	header := http.Header{"Cookie": {cookie.String()}}
	conn, wsRes, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err == nil {
		conn.Close()
		t.Fatal("dial to deleted session succeeded")
	}
	if wsRes == nil || wsRes.StatusCode != http.StatusNotFound {
		t.Fatalf("dial to deleted session: response = %v, want 404", wsRes)
	}
	wsRes.Body.Close()
}

func dialWS(t *testing.T, srv *httptest.Server, cookie *http.Cookie, sessionID string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?session=" + url.QueryEscape(sessionID) + "&cols=100&rows=30"
	header := http.Header{"Cookie": {cookie.String()}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readOutputUntil(t *testing.T, conn *websocket.Conn, needle string) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var output strings.Builder
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read (got %q): %v", output.String(), err)
		}
		if len(data) == 0 || data[0] != frameOutput {
			continue
		}
		output.Write(data[1:])
		if strings.Contains(output.String(), needle) {
			return output.String()
		}
	}
}

func TestWebSocketInputAndReplay(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	if cookie == nil {
		t.Fatal("login failed")
	}
	id := createSession(t, srv, cookie)

	conn := dialWS(t, srv, cookie, id)
	marker := fmt.Sprintf("term-share-%d", time.Now().UnixNano())
	if err := conn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + marker + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readOutputUntil(t, conn, marker)
	_ = conn.Close()

	reconnected := dialWS(t, srv, cookie, id)
	readOutputUntil(t, reconnected, marker)
}

func TestSharedSession(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	if cookie == nil {
		t.Fatal("login failed")
	}
	id := createSession(t, srv, cookie)

	first := dialWS(t, srv, cookie, id)
	second := dialWS(t, srv, cookie, id)
	marker := fmt.Sprintf("shared-%d", time.Now().UnixNano())
	if err := first.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + marker + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readOutputUntil(t, second, marker)
}

func TestNetInterval(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	if cookie == nil {
		t.Fatal("login failed")
	}
	id := createSession(t, srv, cookie)

	conn := dialWS(t, srv, cookie, id)
	if err := conn.WriteJSON(clientMsg{Type: "net", Interval: 10}); err != nil {
		t.Fatalf("write net: %v", err)
	}
	marker := fmt.Sprintf("net-%d", time.Now().UnixNano())
	if err := conn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + marker + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readOutputUntil(t, conn, marker)
}

func TestShellRestart(t *testing.T) {
	sess := newSession("/bin/bash")
	if err := sess.start(); err != nil {
		t.Fatalf("start session: %v", err)
	}
	t.Cleanup(sess.close)

	time.Sleep(300 * time.Millisecond)
	sess.input([]byte("exit\r"))

	marker := fmt.Sprintf("restart-%d", time.Now().UnixNano())
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		sess.input([]byte("echo " + marker + "\r"))
		time.Sleep(300 * time.Millisecond)
		sess.mu.Lock()
		snapshot := string(sess.buf.Snapshot())
		sess.mu.Unlock()
		if strings.Contains(snapshot, marker) {
			return
		}
	}
	t.Fatal("shell did not restart after exit")
}

func TestRingWrap(t *testing.T) {
	r := newRing(5)
	r.Write([]byte("abc"))
	r.Write([]byte("def"))
	if got := string(r.Snapshot()); got != "bcdef" {
		t.Fatalf("snapshot = %q, want %q", got, "bcdef")
	}
	r.Write([]byte("0123456789"))
	if got := string(r.Snapshot()); got != "56789" {
		t.Fatalf("snapshot = %q, want %q", got, "56789")
	}
}

func TestShellFromPasswd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "passwd")
	content := strings.Join([]string{
		"root:x:0:0::/root:/bin/sh",
		"user:x:1000:1000::/home/user:/bin/sh",
		"bad:x:1001:1001::/home/bad:/nonexistent/shell",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := shellFromPasswd(path, "1000"); got != "/bin/sh" {
		t.Fatalf("shell = %q, want /bin/sh", got)
	}
	if got := shellFromPasswd(path, "1001"); got != "" {
		t.Fatalf("shell for missing binary = %q, want empty", got)
	}
	if got := shellFromPasswd(path, "1002"); got != "" {
		t.Fatalf("shell for unknown uid = %q, want empty", got)
	}
	if got := shellFromPasswd(filepath.Join(t.TempDir(), "missing"), "1000"); got != "" {
		t.Fatalf("shell for missing passwd = %q, want empty", got)
	}
}
