package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const testToken = "test-token-0123456789"

func newTestServer(t *testing.T) (*httptest.Server, *manager) {
	t.Helper()
	m := newManager("/bin/bash", "")
	t.Cleanup(m.closeAll)
	uploads, err := newUploadHandler(t.TempDir())
	if err != nil {
		t.Fatalf("uploads: %v", err)
	}
	pushSvc, err := newPushService(t.TempDir())
	if err != nil {
		t.Fatalf("push: %v", err)
	}
	srv := httptest.NewServer(securityHeaders(newHandler(newAuth(testToken), m, uploads, pushSvc)))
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
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("session check with cookie: status = %d", res.StatusCode)
	}
	var session struct {
		ReadOnly bool `json:"readOnly"`
	}
	if err := json.NewDecoder(res.Body).Decode(&session); err != nil {
		t.Fatalf("decode session check: %v", err)
	}
	if session.ReadOnly {
		t.Fatal("owner session reported as read-only")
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

func loginPayload(t *testing.T, srv *httptest.Server, payload any) (*http.Cookie, int) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(srv.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer res.Body.Close()
	for _, cookie := range res.Cookies() {
		if cookie.Name == sessionCookie {
			return cookie, res.StatusCode
		}
	}
	return nil, res.StatusCode
}

func doRequest(t *testing.T, method, url string, cookie *http.Cookie, body io.Reader, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func shareSession(t *testing.T, srv *httptest.Server, cookie *http.Cookie, id string) string {
	t.Helper()
	res := doRequest(t, http.MethodPost, srv.URL+"/api/sessions/"+url.PathEscape(id)+"/share", cookie, nil, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("share: status = %d", res.StatusCode)
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("share: %v", err)
	}
	if body.Token == "" {
		t.Fatal("share: empty token")
	}
	return body.Token
}

func TestLinkCodeLogin(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)

	res := doRequest(t, http.MethodPost, srv.URL+"/api/link", cookie, nil, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("link: status = %d", res.StatusCode)
	}
	var link struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(res.Body).Decode(&link); err != nil {
		t.Fatalf("link: %v", err)
	}
	if link.Code == "" {
		t.Fatal("link: empty code")
	}

	linkCookie, status := loginPayload(t, srv, map[string]string{"code": link.Code})
	if status != http.StatusNoContent || linkCookie == nil {
		t.Fatalf("login with code: status = %d, want %d", status, http.StatusNoContent)
	}
	if _, status := loginPayload(t, srv, map[string]string{"code": link.Code}); status != http.StatusUnauthorized {
		t.Fatalf("reused code: status = %d, want %d", status, http.StatusUnauthorized)
	}
}

func TestShareReadOnly(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	id := createSession(t, srv, cookie)
	token := shareSession(t, srv, cookie, id)

	shareCookie, status := loginPayload(t, srv, map[string]string{"share": token})
	if status != http.StatusNoContent || shareCookie == nil {
		t.Fatalf("share login: status = %d, want %d", status, http.StatusNoContent)
	}

	res := doRequest(t, http.MethodGet, srv.URL+"/api/session", shareCookie, nil, "")
	var identity struct {
		ReadOnly bool   `json:"readOnly"`
		Session  string `json:"session"`
	}
	if err := json.NewDecoder(res.Body).Decode(&identity); err != nil {
		t.Fatalf("session check: %v", err)
	}
	if !identity.ReadOnly || identity.Session != id {
		t.Fatalf("identity = %+v, want read-only session %s", identity, id)
	}

	if ids := listSessions(t, srv, shareCookie); len(ids) != 1 || ids[0] != id {
		t.Fatalf("read-only sessions = %v, want [%s]", ids, id)
	}

	if res := doRequest(t, http.MethodPost, srv.URL+"/api/sessions", shareCookie, nil, ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only create: status = %d, want %d", res.StatusCode, http.StatusForbidden)
	}
	if res := doRequest(t, http.MethodDelete, srv.URL+"/api/sessions/"+url.PathEscape(id), shareCookie, nil, ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only delete: status = %d, want %d", res.StatusCode, http.StatusForbidden)
	}
	if res := doRequest(t, http.MethodPost, srv.URL+"/api/upload", shareCookie, nil, ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only upload: status = %d, want %d", res.StatusCode, http.StatusForbidden)
	}
	if res := doRequest(t, http.MethodGet, srv.URL+"/api/notifications", shareCookie, nil, ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only notifications: status = %d, want %d", res.StatusCode, http.StatusForbidden)
	}

	ownerConn := dialWS(t, srv, cookie, id)
	marker := fmt.Sprintf("shared-view-%d", time.Now().UnixNano())
	if err := ownerConn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + marker + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readOutputUntil(t, ownerConn, marker)

	sharedConn := dialWS(t, srv, shareCookie, id)
	readOutputUntil(t, sharedConn, marker)

	forbidden := fmt.Sprintf("readonly-typing-%d", time.Now().UnixNano())
	if err := sharedConn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + forbidden + "\r")}); err != nil {
		t.Fatalf("write read-only input: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	after := fmt.Sprintf("after-%d", time.Now().UnixNano())
	if err := ownerConn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + after + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	output := readOutputUntil(t, ownerConn, after)
	if strings.Contains(output, forbidden) {
		t.Fatalf("read-only input reached the shell: %q", output)
	}

	if res := doRequest(t, http.MethodDelete, srv.URL+"/api/sessions/"+url.PathEscape(id)+"/share", cookie, nil, ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke share: status = %d", res.StatusCode)
	}
	if res := doRequest(t, http.MethodGet, srv.URL+"/api/sessions", shareCookie, nil, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked share cookie: status = %d, want %d", res.StatusCode, http.StatusUnauthorized)
	}
}

func TestUpload(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("hello upload")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	res := doRequest(t, http.MethodPost, srv.URL+"/api/upload", cookie, &body, writer.FormDataContentType())
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload: status = %d", res.StatusCode)
	}
	var uploaded struct {
		Files []string `json:"files"`
	}
	if err := json.NewDecoder(res.Body).Decode(&uploaded); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if len(uploaded.Files) != 1 {
		t.Fatalf("uploaded files = %v, want one", uploaded.Files)
	}
	path := uploaded.Files[0]
	if !strings.HasSuffix(path, "note.txt") {
		t.Fatalf("uploaded path = %q, want suffix note.txt", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read upload: %v", err)
	}
	if string(data) != "hello upload" {
		t.Fatalf("uploaded content = %q", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("uploaded file mode = %o, want 600", info.Mode().Perm())
	}

	var anonymous bytes.Buffer
	anonWriter := multipart.NewWriter(&anonymous)
	anonPart, _ := anonWriter.CreateFormFile("file", "note.txt")
	_, _ = anonPart.Write([]byte("x"))
	_ = anonWriter.Close()
	if res := doRequest(t, http.MethodPost, srv.URL+"/api/upload", nil, &anonymous, anonWriter.FormDataContentType()); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: status = %d, want %d", res.StatusCode, http.StatusUnauthorized)
	}
}

func TestNotifyBroadcast(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)
	id := createSession(t, srv, cookie)
	conn := dialWS(t, srv, cookie, id)

	notifyBody := strings.NewReader(`{"title":"Claude","body":"finished"}`)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/notify", notifyBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("notify: status = %d, want %d", res.StatusCode, http.StatusNoContent)
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws notify read: %v", err)
		}
		if messageType != websocket.TextMessage {
			continue
		}
		var message struct {
			Type  string `json:"type"`
			ID    int64  `json:"id"`
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		if err := json.Unmarshal(data, &message); err != nil {
			t.Fatalf("ws notify decode: %v", err)
		}
		if message.Type != "notify" || message.Title != "Claude" || message.Body != "finished" || message.ID == 0 {
			t.Fatalf("ws notify = %+v", message)
		}
		break
	}

	res = doRequest(t, http.MethodGet, srv.URL+"/api/notifications?since=0", cookie, nil, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("notifications: status = %d", res.StatusCode)
	}
	var log struct {
		Notifications []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"notifications"`
		Last int64 `json:"last"`
	}
	if err := json.NewDecoder(res.Body).Decode(&log); err != nil {
		t.Fatalf("notifications: %v", err)
	}
	if len(log.Notifications) != 1 || log.Notifications[0].Title != "Claude" || log.Last != log.Notifications[0].ID {
		t.Fatalf("notifications = %+v", log)
	}

	bad, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/notify", strings.NewReader(`{"title":"x"}`))
	bad.Header.Set("Authorization", "Bearer wrong-token")
	badRes, err := http.DefaultClient.Do(bad)
	if err != nil {
		t.Fatal(err)
	}
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("notify with wrong token: status = %d, want %d", badRes.StatusCode, http.StatusUnauthorized)
	}
}

func TestPushKeys(t *testing.T) {
	srv, _ := newTestServer(t)
	cookie, _ := login(t, srv, testToken)

	res := doRequest(t, http.MethodGet, srv.URL+"/api/push/key", cookie, nil, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("push key: status = %d", res.StatusCode)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(res.Body).Decode(&key); err != nil {
		t.Fatalf("push key: %v", err)
	}
	if key.Key == "" {
		t.Fatal("push key is empty")
	}

	sub := strings.NewReader(`{"endpoint":"https://example.invalid/push","keys":{"p256dh":"key","auth":"auth"}}`)
	if res := doRequest(t, http.MethodPost, srv.URL+"/api/push/subscribe", cookie, sub, "application/json"); res.StatusCode != http.StatusNoContent {
		t.Fatalf("subscribe: status = %d", res.StatusCode)
	}
	unsub := strings.NewReader(`{"endpoint":"https://example.invalid/push"}`)
	if res := doRequest(t, http.MethodPost, srv.URL+"/api/push/unsubscribe", cookie, unsub, "application/json"); res.StatusCode != http.StatusNoContent {
		t.Fatalf("unsubscribe: status = %d", res.StatusCode)
	}
}

func TestTmuxSessionSurvivesManagerRestart(t *testing.T) {
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not installed")
	}
	t.Setenv("TMUX_TMPDIR", t.TempDir())

	m1 := newManager("/bin/bash", tmuxPath)
	t.Cleanup(m1.closeAll)
	id, _, err := m1.create()
	if err != nil {
		t.Fatalf("create tmux session: %v", err)
	}
	t.Cleanup(func() {
		_ = exec.Command(tmuxPath, "kill-session", "-t", "ts-"+id).Run()
	})

	m2 := newManager("/bin/bash", tmuxPath)
	t.Cleanup(m2.closeAll)
	m2.refresh()
	if m2.get(id) == nil {
		t.Fatal("tmux session was not restored after restart")
	}
	if !m2.remove(id) {
		t.Fatal("remove restored session failed")
	}
	out, _ := exec.Command(tmuxPath, "list-sessions", "-F", "#{session_name}").Output()
	if strings.Contains(string(out), "ts-"+id) {
		t.Fatalf("tmux session still alive: %q", out)
	}
}

func TestTmuxWebSocketSurvivesRestart(t *testing.T) {
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not installed")
	}
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	resetTmux := func(name string) {
		_ = exec.Command(tmuxPath, "kill-session", "-t", name).Run()
	}

	m1 := newManager("/bin/bash", tmuxPath)
	uploads, err := newUploadHandler(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv1 := httptest.NewServer(securityHeaders(newHandler(newAuth(testToken), m1, uploads, nil)))
	cookie, _ := login(t, srv1, testToken)
	id := createSession(t, srv1, cookie)
	conn := dialWS(t, srv1, cookie, id)
	marker := fmt.Sprintf("tmux-survive-%d", time.Now().UnixNano())
	if err := conn.WriteJSON(clientMsg{Type: "input", Data: []byte("echo " + marker + "\r")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readOutputUntil(t, conn, marker)
	_ = conn.Close()
	m1.closeAll()
	srv1.Close()

	t.Cleanup(func() { resetTmux("ts-" + id) })
	m2 := newManager("/bin/bash", tmuxPath)
	t.Cleanup(m2.closeAll)
	srv2 := httptest.NewServer(securityHeaders(newHandler(newAuth(testToken), m2, uploads, nil)))
	t.Cleanup(srv2.Close)
	cookie2, _ := login(t, srv2, testToken)
	reconnected := dialWS(t, srv2, cookie2, id)
	readOutputUntil(t, reconnected, marker)
}
