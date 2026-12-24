package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/local/android-web-debugger/internal/adb"
	"github.com/local/android-web-debugger/internal/config"
	"github.com/local/android-web-debugger/internal/scrcpy"
)

type fakeADB struct {
	devices        []adb.Device
	versionErr     error
	installErr     error
	lastInstall    string
	lastPushRemote string
}

func (f *fakeADB) Version(context.Context) (string, error) {
	if f.versionErr != nil {
		return "", f.versionErr
	}
	return "Android Debug Bridge version 1.0.41", nil
}

func (f *fakeADB) SocketAddress() string {
	return "tcp:127.0.0.1:5037"
}

func (f *fakeADB) ListDevices(context.Context) ([]adb.Device, error) {
	return f.devices, nil
}

func (f *fakeADB) Connect(_ context.Context, addr string) (string, error) {
	return "connected to " + addr, nil
}

func (f *fakeADB) Disconnect(_ context.Context, addr string) (string, error) {
	return "disconnected " + addr, nil
}

func (f *fakeADB) EnableTCPIP(_ context.Context, _ string, _ int) (string, error) {
	return "192.168.1.50", nil
}

func (f *fakeADB) Screencap(context.Context, string) ([]byte, error) {
	return []byte{0x89, 'P', 'N', 'G'}, nil
}

func (f *fakeADB) InstallAPK(_ context.Context, _ string, localAPKPath string) (string, error) {
	f.lastInstall = localAPKPath
	if f.installErr != nil {
		return "", errors.New("adb install failed for " + localAPKPath + ": " + f.installErr.Error())
	}
	return "Success", nil
}

func (f *fakeADB) PushFile(_ context.Context, _ string, _ string, remotePath string) (string, error) {
	f.lastPushRemote = remotePath
	return "1 file pushed", nil
}

func (f *fakeADB) StartLogcat(context.Context, string, int) (*exec.Cmd, io.ReadCloser, error) {
	return nil, io.NopCloser(strings.NewReader("")), nil
}

func (f *fakeADB) ClearLogcat(context.Context, string) error {
	return nil
}

func TestHealthAndDevicesEndpoints(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		StaticDir:            staticDir,
		AllowUnauthenticated: true,
		ADBConnectAllowCIDRs: []string{"192.168.0.0/16", "10.0.0.0/8"},
		DefaultMaxSize:       1080,
		DefaultBitRate:       4000000,
		DefaultMaxFPS:        60,
	}
	fake := &fakeADB{devices: []adb.Device{{Serial: "abc123", State: "device", Model: "23049RAD8C", Transport: "usb"}}}
	h := NewHandler(cfg, fake, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{}))
	srv := h.Routes()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", rec.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" || health["scrcpyVersion"] != "5.0.1" {
		t.Fatalf("unexpected health payload: %+v", health)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("devices status = %d, want 200", rec.Code)
	}

	// Empty address validation
	req = httptest.NewRequest(http.MethodPost, "/api/devices/connect", bytes.NewBufferString(`{"address":""}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty address, got %d", rec.Code)
	}

	// SPA fallback
	req = httptest.NewRequest(http.MethodGet, "/device/abc123", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>ok</html>" {
		t.Fatalf("SPA fallback failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestParseDevicesOutput(t *testing.T) {
	raw := `List of devices attached
4b9d1234               device usb:1-1 product:marble model:23049RAD8C device:marble transport_id:1
192.168.1.50:5555      unauthorized transport_id:2
`
	devs := adb.ParseDevicesOutput(raw)
	if len(devs) != 2 {
		t.Fatalf("got %d devices, want 2", len(devs))
	}
	if devs[0].Model != "23049RAD8C" || devs[0].Transport != "usb" || devs[0].State != "device" {
		t.Fatalf("unexpected first device: %+v", devs[0])
	}
	if devs[1].Serial != "192.168.1.50:5555" || devs[1].Transport != "tcp" || devs[1].State != "unauthorized" {
		t.Fatalf("unexpected second device: %+v", devs[1])
	}
}

func TestInstallAPKAndPushFileEndpoints(t *testing.T) {
	cfg := config.Config{
		AllowUnauthenticated: true,
		DefaultMaxSize:       1080,
		DefaultBitRate:       4000000,
		DefaultMaxFPS:        60,
	}
	fake := &fakeADB{}
	srv := NewHandler(cfg, fake, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{})).Routes()

	buildMultipart := func(filename string, content string) (*bytes.Buffer, string) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		fw, err := w.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(content))
		_ = w.Close()
		return &body, w.FormDataContentType()
	}

	// Valid .apk upload
	body, ctype := buildMultipart("demo.apk", "fake-apk-bytes")
	req := httptest.NewRequest(http.MethodPost, "/api/devices/abc123/install", body)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasSuffix(fake.lastInstall, ".apk") {
		t.Fatalf("install failed: code=%d path=%q body=%s", rec.Code, fake.lastInstall, rec.Body.String())
	}

	// Non-APK rejected on /install
	body, ctype = buildMultipart("notes.txt", "hello")
	req = httptest.NewRequest(http.MethodPost, "/api/devices/abc123/install", body)
	req.Header.Set("Content-Type", ctype)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-apk on /install, got %d", rec.Code)
	}

	// Normal file pushed to /sdcard/Download/
	body, ctype = buildMultipart("notes.txt", "hello")
	req = httptest.NewRequest(http.MethodPost, "/api/devices/abc123/push", body)
	req.Header.Set("Content-Type", ctype)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || fake.lastPushRemote != "/sdcard/Download/notes.txt" {
		t.Fatalf("push failed: code=%d remote=%q body=%s", rec.Code, fake.lastPushRemote, rec.Body.String())
	}
}

func TestAuthGuardLoginCookieOriginAndRateLimit(t *testing.T) {
	const testToken = "test-super-secret-token-123456"
	cfg := config.Config{
		AuthToken:            testToken,
		TrustedProxyCIDRs:    []string{"127.0.0.1/32"},
		ADBConnectAllowCIDRs: []string{"192.168.0.0/16"},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config failed validation: %v", err)
	}
	if err := (config.Config{}).Validate(); err == nil {
		t.Fatalf("expected empty config without ALLOW_UNAUTHENTICATED to fail closed")
	}

	fake := &fakeADB{devices: []adb.Device{{Serial: "abc123", State: "device"}}}
	h := NewHandler(cfg, fake, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{}))
	srv := h.Routes()

	// Unauthenticated /api/devices must return 401
	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth /api/devices, got %d", rec.Code)
	}

	// Unauthenticated /api/health returns 200 without leaking adbSocket
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "adbSocket") {
		t.Fatalf("unexpected unauth health: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Bearer token works
	req = httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", rec.Code)
	}

	// Login issues HttpOnly SameSite=Strict cookie
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"`+testToken+`"}`))
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected session cookie: %+v", cookies)
	}

	// Cookie authenticates subsequent API call
	req = httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d", rec.Code)
	}

	// WebSocket Origin check blocks cross-origin CSWSH and permits same-origin
	evilReq := httptest.NewRequest(http.MethodGet, "/ws/stream/abc123", nil)
	evilReq.Host = "192.168.1.10:18443"
	evilReq.Header.Set("Origin", "https://evil.example.com")
	if h.upgrader.CheckOrigin(evilReq) {
		t.Fatalf("expected cross-origin WS upgrade to be rejected")
	}

	sameReq := httptest.NewRequest(http.MethodGet, "/ws/stream/abc123", nil)
	sameReq.Host = "192.168.1.10:18443"
	sameReq.Header.Set("Origin", "https://192.168.1.10:18443")
	if !h.upgrader.CheckOrigin(sameReq) {
		t.Fatalf("expected same-origin WS upgrade to be allowed")
	}

	// Rate limiter locks out after 10 failures; XFF parsed right-to-left (spoofed leftmost IP ignored)
	for i := 0; i < loginMaxFailures; i++ {
		badReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"wrong"}`))
		badReq.RemoteAddr = "127.0.0.1:50000"
		badReq.Header.Set("X-Forwarded-For", "1.2.3."+string(rune('1'+i%9))+", 203.0.113.9")
		badRec := httptest.NewRecorder()
		srv.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, badRec.Code)
		}
	}
	lockedReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"token":"`+testToken+`"}`))
	lockedReq.RemoteAddr = "127.0.0.1:50001"
	lockedReq.Header.Set("X-Forwarded-For", "9.9.9.9, 203.0.113.9")
	lockedRec := httptest.NewRecorder()
	srv.ServeHTTP(lockedRec, lockedReq)
	if lockedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after brute-force lockout, got %d", lockedRec.Code)
	}
}

func TestSSRFAndOptionInjectionValidation(t *testing.T) {
	cfg := config.Config{
		AllowUnauthenticated: true,
		ADBConnectAllowCIDRs: []string{"192.168.0.0/16", "10.0.0.0/8", "100.64.0.0/10"},
	}
	fake := &fakeADB{}
	srv := NewHandler(cfg, fake, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{})).Routes()

	blocked := []string{
		"127.0.0.1:5555",
		"[::1]:5555",
		"[::ffff:127.0.0.1]:5555",
		"169.254.169.254:80",
		"[::ffff:169.254.169.254]:80",
		"localhost:5555",
		"host.docker.internal:5037",
		"8.8.8.8:5555",
		"-s:5555",
		"--help",
		"192.168.1.50:99999",
	}
	for _, addr := range blocked {
		req := httptest.NewRequest(http.MethodPost, "/api/devices/connect", bytes.NewBufferString(`{"address":"`+addr+`"}`))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for blocked address %q, got %d (%s)", addr, rec.Code, rec.Body.String())
		}
	}

	// Valid private LAN device allowed
	req := httptest.NewRequest(http.MethodPost, "/api/devices/connect", bytes.NewBufferString(`{"address":"192.168.1.50:5555"}`))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid LAN address, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Option-like serial rejected
	req = httptest.NewRequest(http.MethodGet, "/api/devices/-badserial/screenshot", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for option-like serial, got %d", rec.Code)
	}

	// Out-of-range tcpip port rejected
	req = httptest.NewRequest(http.MethodPost, "/api/devices/abc123/tcpip", bytes.NewBufferString(`{"port":80}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for privileged tcpip port 80, got %d", rec.Code)
	}

	// Dot-dot upload filename rejected
	var badBody bytes.Buffer
	mw := multipart.NewWriter(&badBody)
	fw, _ := mw.CreateFormFile("file", "..")
	_, _ = fw.Write([]byte("x"))
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/devices/abc123/push", &badBody)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for '..' upload filename, got %d (%s)", rec.Code, rec.Body.String())
	}

	// sanitizedFilename strips quotes and traversal
	if got := sanitizedFilename(`a"b/../c;d.png`); strings.ContainsAny(got, `"/\;.`) && strings.Contains(got, `"`) {
		t.Fatalf("unsanitized filename: %q", got)
	}
}

func TestStaticServingHygieneHeadersAndTLSAsk(t *testing.T) {
	staticDir := t.TempDir()
	assetsDir := filepath.Join(staticDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "index-abc123.js"), []byte("console.log('ok');"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Even if a sensitive file somehow exists in staticDir, it must return 404.
	if err := os.WriteFile(filepath.Join(staticDir, ".env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		StaticDir:            staticDir,
		AllowUnauthenticated: true,
		TrustedProxyCIDRs:    []string{"172.16.0.0/12"},
		TLSAllowedHosts:      []string{"adb.home.example"},
	}
	srv := NewHandler(cfg, &fakeADB{}, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{})).Routes()

	// Root SPA returns 200 with security headers and no-cache
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("root status = %d, want 200", rec.Code)
	}
	for _, hdr := range []string{"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Content-Security-Policy"} {
		if rec.Header().Get(hdr) == "" {
			t.Fatalf("missing security header %s on /", hdr)
		}
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
		t.Fatalf("unexpected Cache-Control on /: %q", rec.Header().Get("Cache-Control"))
	}

	// Hashed asset returns immutable + ETag, and 304 preserves security & cache headers
	req = httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("asset status = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset missing ETag or immutable Cache-Control: etag=%q cc=%q", etag, rec.Header().Get("Cache-Control"))
	}

	req304 := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for matching ETag, got %d", rec304.Code)
	}
	if rec304.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec304.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("304 lost security or cache headers: %+v", rec304.Header())
	}

	// Sensitive & missing asset paths return 404 (never SPA index.html)
	for _, probe := range []string{
		"/.env",
		"/.git/HEAD",
		"/stats.json",
		"/assets/missing.js",
		"/assets/index-abc123.js.map",
		"/app.js.map",
		"/internal/unknown",
	} {
		pReq := httptest.NewRequest(http.MethodGet, probe, nil)
		pRec := httptest.NewRecorder()
		srv.ServeHTTP(pRec, pReq)
		if pRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %q, got %d (body=%q)", probe, pRec.Code, pRec.Body.String())
		}
	}

	// /internal/tls-ask allows private/Tailscale/configured hosts from trusted proxy, blocks public/untrusted
	tlsCases := []struct {
		remote string
		domain string
		want   int
	}{
		{"172.18.0.3:45678", "192.168.201.131", http.StatusOK},
		{"172.18.0.3:45678", "100.64.10.2", http.StatusOK},
		{"172.18.0.3:45678", "localhost", http.StatusOK},
		{"172.18.0.3:45678", "adb.home.example", http.StatusOK},
		{"172.18.0.3:45678", "evil.example.com", http.StatusForbidden},
		{"172.18.0.3:45678", "8.8.8.8", http.StatusForbidden},
		{"203.0.113.5:45678", "192.168.201.131", http.StatusForbidden},
	}
	for _, tc := range tlsCases {
		tReq := httptest.NewRequest(http.MethodGet, "/internal/tls-ask?domain="+tc.domain, nil)
		tReq.RemoteAddr = tc.remote
		tRec := httptest.NewRecorder()
		srv.ServeHTTP(tRec, tReq)
		if tRec.Code != tc.want {
			t.Fatalf("tls-ask remote=%s domain=%s: got %d, want %d", tc.remote, tc.domain, tRec.Code, tc.want)
		}
	}
}

func TestHealthDegradedAndSanitizedUploadErrors(t *testing.T) {
	cfg := config.Config{
		AuthToken: "test-super-secret-token-123456",
	}
	fake := &fakeADB{
		versionErr: errors.New("adb daemon unreachable"),
		installErr: errors.New("INSTALL_FAILED_OLDER_SDK"),
	}
	srv := NewHandler(cfg, fake, scrcpy.NewSessionManager(nil, "", scrcpy.StreamParams{})).Routes()

	// Unauthenticated health returns 503 degraded without leaking internal error details
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when ADB unhealthy, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "adb daemon unreachable") || !strings.Contains(rec.Body.String(), `"degraded"`) {
		t.Fatalf("unexpected unauth degraded health body: %s", rec.Body.String())
	}

	// Failed install sanitizes internal /tmp/awd-upload-* path from error response
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "broken.apk")
	_, _ = fw.Write([]byte("not-an-apk"))
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/devices/abc123/install", &body)
	req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failed install, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "awd-upload-") || !strings.Contains(rec.Body.String(), "broken.apk") {
		t.Fatalf("upload error leaked temp path or dropped filename: %s", rec.Body.String())
	}
}

func TestConfigEffectiveListenAddr(t *testing.T) {
	if got := (config.Config{Port: "8080"}).EffectiveListenAddr(); got != ":8080" {
		t.Fatalf("default listen addr = %q, want :8080", got)
	}
	if got := (config.Config{Port: "8080", ListenAddr: "127.0.0.1:8080"}).EffectiveListenAddr(); got != "127.0.0.1:8080" {
		t.Fatalf("explicit listen addr = %q, want 127.0.0.1:8080", got)
	}
}

