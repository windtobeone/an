package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/local/android-web-debugger/internal/adb"
	"github.com/local/android-web-debugger/internal/config"
	"github.com/local/android-web-debugger/internal/scrcpy"
)

const (
	maxUploadBytes        = 512 << 20 // 512 MB
	maxConcurrentUploads  = 2
	maxConcurrentLogcats  = 8
	contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self' ws: wss:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
)

var (
	tailscaleCGNATPrefix    = netip.MustParsePrefix("100.64.0.0/10")
	blockedStaticExtensions = map[string]struct{}{
		".map": {}, ".env": {}, ".pem": {}, ".key": {}, ".crt": {},
		".p12": {}, ".pfx": {}, ".sqlite": {}, ".sqlite3": {}, ".db": {},
		".bak": {}, ".orig": {}, ".swp": {}, ".log": {},
	}
	blockedStaticBasenames = map[string]struct{}{
		"stats.json":        {},
		"package.json":      {},
		"package-lock.json": {},
	}
	nonSPAStaticExtensions = map[string]struct{}{
		".js": {}, ".mjs": {}, ".cjs": {}, ".css": {}, ".wasm": {},
		".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".svg": {},
		".ico": {}, ".webp": {}, ".woff": {}, ".woff2": {}, ".ttf": {},
		".eot": {}, ".otf": {}, ".json": {}, ".xml": {}, ".txt": {},
	}
)

// ADBClient defines ADB operations required by the HTTP/WebSocket handlers.
type ADBClient interface {
	Version(ctx context.Context) (string, error)
	SocketAddress() string
	ListDevices(ctx context.Context) ([]adb.Device, error)
	Connect(ctx context.Context, address string) (string, error)
	Disconnect(ctx context.Context, address string) (string, error)
	EnableTCPIP(ctx context.Context, serial string, port int) (string, error)
	Screencap(ctx context.Context, serial string) ([]byte, error)
	InstallAPK(ctx context.Context, serial, localAPKPath string) (string, error)
	PushFile(ctx context.Context, serial, localPath, remotePath string) (string, error)
	StartLogcat(ctx context.Context, serial string, tail int) (*exec.Cmd, io.ReadCloser, error)
	ClearLogcat(ctx context.Context, serial string) error
}

// Handler serves REST APIs, WebSocket stream connections, and static SPA assets.
type Handler struct {
	cfg             config.Config
	adbMgr          ADBClient
	sessions        *scrcpy.SessionManager
	auth            *authGuard
	connectAllowNet []netip.Prefix
	tlsAllowedHosts map[string]struct{}
	uploadSem       chan struct{}
	logcatSem       chan struct{}
	upgrader        websocket.Upgrader
}

// NewHandler creates an HTTP handler wired to ADB and scrcpy session managers.
func NewHandler(cfg config.Config, adbMgr ADBClient, sessions *scrcpy.SessionManager) *Handler {
	auth := newAuthGuard(cfg.AuthToken, cfg.AllowUnauthenticated, cfg.AllowedOrigins, cfg.TrustedProxyCIDRs)
	tlsHosts := make(map[string]struct{}, len(cfg.TLSAllowedHosts))
	for _, host := range cfg.TLSAllowedHosts {
		h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if h != "" {
			tlsHosts[h] = struct{}{}
		}
	}
	h := &Handler{
		cfg:             cfg,
		adbMgr:          adbMgr,
		sessions:        sessions,
		auth:            auth,
		connectAllowNet: parseCIDRs(cfg.ADBConnectAllowCIDRs),
		tlsAllowedHosts: tlsHosts,
		uploadSem:       make(chan struct{}, maxConcurrentUploads),
		logcatSem:       make(chan struct{}, maxConcurrentLogcats),
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 65536,
		CheckOrigin:     auth.checkWebSocketOrigin,
	}
	return h
}

// Routes builds the HTTP router for API, WebSocket, and SPA static serving.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", h.handleHealth)
	mux.HandleFunc("GET /api/auth/status", h.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", h.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", h.handleAuthLogout)
	mux.HandleFunc("GET /internal/tls-ask", h.handleInternalTLSAsk)
	mux.HandleFunc("GET /api/devices", h.requireAuth(h.handleListDevices))
	mux.HandleFunc("POST /api/devices/connect", h.requireAuth(h.handleConnectDevice))
	mux.HandleFunc("POST /api/devices/disconnect", h.requireAuth(h.handleDisconnectDevice))
	mux.HandleFunc("POST /api/devices/{serial}/tcpip", h.requireAuth(h.handleEnableTCPIP))
	mux.HandleFunc("GET /api/devices/{serial}/screenshot", h.requireAuth(h.handleScreenshot))
	mux.HandleFunc("POST /api/devices/{serial}/install", h.requireAuth(h.handleInstallAPK))
	mux.HandleFunc("POST /api/devices/{serial}/push", h.requireAuth(h.handlePushFile))
	mux.HandleFunc("GET /ws/stream/{serial}", h.requireAuth(h.handleStreamWS))
	mux.HandleFunc("GET /ws/logcat/{serial}", h.requireAuth(h.handleLogcatWS))
	mux.HandleFunc("/", h.handleStatic)
	return securityHeadersMiddleware(mux)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) handleInternalTLSAsk(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	remoteIP, ok := h.auth.remoteAddrIP(r)
	if !ok || (!remoteIP.IsLoopback() && !h.auth.isTrustedProxy(remoteIP)) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}

	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	domain = strings.TrimPrefix(domain, "[")
	domain = strings.TrimSuffix(domain, "]")
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || len(domain) > 255 || strings.ContainsAny(domain, " \t\r\n/\\") {
		writeError(w, http.StatusForbidden, "invalid domain")
		return
	}

	if h.isTLSAllowedHost(domain) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	}
	writeError(w, http.StatusForbidden, "domain not permitted")
}

func (h *Handler) isTLSAllowedHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if _, ok := h.tlsAllowedHosts[host]; ok {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || tailscaleCGNATPrefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *Handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.auth.isAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r)
	}
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"authRequired":  h.auth.authRequired,
		"authenticated": h.auth.isAuthenticated(r),
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !h.auth.authRequired {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	clientIP := h.auth.clientIP(r)
	if !h.auth.limiter.allow(clientIP) {
		writeError(w, http.StatusTooManyRequests, "too many failed login attempts, please retry later")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if !h.auth.verifyToken(strings.TrimSpace(body.Token)) {
		h.auth.limiter.recordFailure(clientIP)
		writeError(w, http.StatusUnauthorized, "invalid access token")
		return
	}

	h.auth.limiter.reset(clientIP)
	if err := h.auth.issueSessionCookie(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	h.auth.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	resp := map[string]any{
		"status":        "ok",
		"scrcpyVersion": "5.0.1",
	}
	if h.auth.isAuthenticated(r) {
		ver, err := h.adbMgr.Version(ctx)
		if err != nil {
			ver = "unavailable: " + err.Error()
		}
		resp["adbVersion"] = ver
		resp["adbSocket"] = h.adbMgr.SocketAddress()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleListDevices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	devices, err := h.adbMgr.ListDevices(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (h *Handler) handleConnectDevice(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	addr, err := ValidateADBConnectAddress(ctx, body.Address, h.connectAllowNet)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	msg, err := h.adbMgr.Connect(ctx, addr)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
	})
}

func (h *Handler) handleDisconnectDevice(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	addr, err := ValidateADBDisconnectAddress(body.Address)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	msg, err := h.adbMgr.Disconnect(ctx, addr)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
	})
}

func (h *Handler) handleEnableTCPIP(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Port int `json:"port"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body.Port == 0 {
		body.Port = 5555
	}
	if body.Port < 1024 || body.Port > 65535 {
		writeError(w, http.StatusBadRequest, "port must be between 1024 and 65535")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	ip, err := h.adbMgr.EnableTCPIP(ctx, serial, body.Port)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"ip":   ip,
		"port": body.Port,
	})
}

func (h *Handler) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	pngBytes, err := h.adbMgr.Screencap(ctx, serial)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", `attachment; filename="screenshot-`+sanitizedFilename(serial)+`.png"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

func (h *Handler) handleInstallAPK(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	select {
	case h.uploadSem <- struct{}{}:
		defer func() { <-h.uploadSem }()
	default:
		writeError(w, http.StatusTooManyRequests, "another upload is already in progress, please retry")
		return
	}

	tmpPath, filename, err := saveUploadedTempFile(w, r, ".apk")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	out, err := h.adbMgr.InstallAPK(ctx, serial, tmpPath)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"filename": filename,
		"output":   out,
	})
}

func (h *Handler) handlePushFile(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	select {
	case h.uploadSem <- struct{}{}:
		defer func() { <-h.uploadSem }()
	default:
		writeError(w, http.StatusTooManyRequests, "another upload is already in progress, please retry")
		return
	}

	tmpPath, filename, err := saveUploadedTempFile(w, r, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	defer os.Remove(tmpPath)

	remotePath := "/sdcard/Download/" + sanitizedFilename(filename)
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	out, err := h.adbMgr.PushFile(ctx, serial, tmpPath, remotePath)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"remotePath": remotePath,
		"output":     out,
	})
}

func saveUploadedTempFile(w http.ResponseWriter, r *http.Request, requiredExt string) (string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		return "", "", errors.New("expected multipart/form-data upload")
	}

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", err
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}

		filename := filepath.Base(part.FileName())
		if filename == "." || filename == ".." || filename == "" || filename == "/" {
			_ = part.Close()
			return "", "", errors.New("invalid upload filename")
		}
		ext := strings.ToLower(filepath.Ext(filename))
		if requiredExt != "" && ext != requiredExt {
			_ = part.Close()
			return "", "", errors.New("only " + requiredExt + " files are supported on /install")
		}
		if len(ext) > 16 || strings.ContainsAny(ext, `/\ "';`) {
			ext = ""
		}

		tmpFile, err := os.CreateTemp("", "awd-upload-*"+ext)
		if err != nil {
			_ = part.Close()
			return "", "", err
		}
		if _, err := io.Copy(tmpFile, part); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpFile.Name())
			_ = part.Close()
			return "", "", err
		}
		_ = tmpFile.Close()
		_ = part.Close()
		return tmpFile.Name(), filename, nil
	}

	return "", "", errors.New("multipart field 'file' is required")
}

func (h *Handler) handleLogcatWS(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	select {
	case h.logcatSem <- struct{}{}:
		defer func() { <-h.logcatSem }()
	default:
		writeError(w, http.StatusTooManyRequests, "too many active logcat streams")
		return
	}

	tail := parsePositiveQueryInt(r, "tail", 200)
	if tail > 2000 {
		tail = 2000
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[logcat] upgrade failed for %s: %v", serial, err)
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(v)
	}

	cmd, stdout, err := h.adbMgr.StartLogcat(ctx, serial, tail)
	if err != nil {
		_ = sendJSON(map[string]any{"type": "status", "state": "error", "message": err.Error()})
		return
	}
	defer func() {
		cancel()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if cmd != nil {
			_ = cmd.Wait()
		}
	}()

	_ = sendJSON(map[string]any{"type": "status", "state": "streaming"})

	linesCh := make(chan string, 512)
	go func() {
		defer close(linesCh)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for scanner.Scan() {
			select {
			case linesCh <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	// Writer loop batches lines every 80ms or 64 lines to keep browser UI responsive.
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		flushTicker := time.NewTicker(80 * time.Millisecond)
		pingTicker := time.NewTicker(25 * time.Second)
		defer flushTicker.Stop()
		defer pingTicker.Stop()

		batch := make([]string, 0, 64)
		flush := func() bool {
			if len(batch) == 0 {
				return true
			}
			err := sendJSON(map[string]any{"type": "logs", "lines": batch})
			batch = batch[:0]
			return err == nil
		}

		for {
			select {
			case line, ok := <-linesCh:
				if !ok {
					_ = flush()
					_ = sendJSON(map[string]any{"type": "status", "state": "stopped", "message": "logcat ended"})
					return
				}
				batch = append(batch, line)
				if len(batch) >= 64 && !flush() {
					return
				}
			case <-flushTicker.C:
				if !flush() {
					return
				}
			case <-pingTicker.C:
				writeMu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				err := conn.WriteMessage(websocket.PingMessage, nil)
				writeMu.Unlock()
				if err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	})

	for {
		msgType, raw, err := conn.ReadMessage()
		if err != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		if msgType != websocket.TextMessage {
			continue
		}
		var cmdMsg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &cmdMsg) == nil && cmdMsg.Type == "clear" {
			clearCtx, clearCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = h.adbMgr.ClearLogcat(clearCtx, serial)
			clearCancel()
		}
	}

	cancel()
	<-writeDone
}

func (h *Handler) handleStreamWS(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	if err := ValidateSerial(serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !h.sessions.HasCapacity(serial) {
		writeError(w, http.StatusTooManyRequests, scrcpy.ErrTooManySessions.Error())
		return
	}

	opts := scrcpy.ClampStreamParams(scrcpy.StreamParams{
		MaxSize: parsePositiveQueryInt(r, "maxSize", h.cfg.DefaultMaxSize),
		BitRate: parsePositiveQueryInt(r, "bitRate", h.cfg.DefaultBitRate),
		MaxFPS:  parsePositiveQueryInt(r, "maxFps", h.cfg.DefaultMaxFPS),
	}, scrcpy.StreamParams{
		MaxSize: h.cfg.DefaultMaxSize,
		BitRate: h.cfg.DefaultBitRate,
		MaxFPS:  h.cfg.DefaultMaxFPS,
	})

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[ws] upgrade failed for %s: %v", serial, err)
		return
	}

	sess, client, err := h.sessions.Subscribe(serial, opts)
	if err != nil {
		_ = conn.WriteJSON(scrcpy.StatusEvent{Type: "status", State: "error", Message: err.Error()})
		_ = conn.Close()
		return
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			h.sessions.Unsubscribe(serial, client)
			_ = conn.Close()
		})
	}
	defer cleanup()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case msg, ok := <-client.Send:
				if !ok {
					return
				}
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				msgType := websocket.TextMessage
				if msg.IsBinary {
					msgType = websocket.BinaryMessage
				}
				if err := conn.WriteMessage(msgType, msg.Data); err != nil {
					return
				}
			case <-ticker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	conn.SetReadLimit(512 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	})

	for {
		msgType, raw, err := conn.ReadMessage()
		if err != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		if msgType != websocket.TextMessage {
			continue
		}
		if err := sess.HandleClientMessage(raw); err != nil {
			log.Printf("[ws:%s] control error: %v", serial, err)
		}
	}

	// Unsubscribe and close socket BEFORE waiting on writeDone so writer exits immediately.
	cleanup()
	<-writeDone
}

func (h *Handler) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	reqPath := r.URL.Path
	if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") ||
		reqPath == "/ws" || strings.HasPrefix(reqPath, "/ws/") ||
		reqPath == "/internal" || strings.HasPrefix(reqPath, "/internal/") {
		writeError(w, http.StatusNotFound, "endpoint not found")
		return
	}

	cleanSlashPath := path.Clean("/" + reqPath)
	if isBlockedStaticPath(reqPath, cleanSlashPath) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	staticDir := h.cfg.StaticDir
	if staticDir == "" {
		writeError(w, http.StatusNotFound, "static assets not configured")
		return
	}
	staticFS := os.DirFS(staticDir)

	relPath := strings.TrimPrefix(cleanSlashPath, "/")
	if relPath == "" {
		relPath = "index.html"
	}

	if fs.ValidPath(relPath) {
		if f, err := staticFS.Open(relPath); err == nil {
			info, statErr := f.Stat()
			if statErr == nil && !info.IsDir() {
				serveStaticFile(w, r, f, info, relPath)
				return
			}
			_ = f.Close()
		}
	}

	// Never SPA-fallback missing hashed assets or explicit static file extensions.
	if relPath == "assets" || strings.HasPrefix(relPath, "assets/") {
		writeError(w, http.StatusNotFound, "asset not found")
		return
	}
	if _, isAssetExt := nonSPAStaticExtensions[strings.ToLower(path.Ext(relPath))]; isAssetExt {
		writeError(w, http.StatusNotFound, "asset not found")
		return
	}

	// SPA fallback to index.html for client-side routes.
	indexFile, err := staticFS.Open("index.html")
	if err != nil {
		writeError(w, http.StatusNotFound, "frontend build not found")
		return
	}
	info, err := indexFile.Stat()
	if err != nil || info.IsDir() {
		_ = indexFile.Close()
		writeError(w, http.StatusNotFound, "frontend build not found")
		return
	}
	serveStaticFile(w, r, indexFile, info, "index.html")
}

func isBlockedStaticPath(rawPath, cleanSlashPath string) bool {
	for _, p := range []string{rawPath, cleanSlashPath} {
		for _, seg := range strings.Split(p, "/") {
			if seg == "" {
				continue
			}
			if strings.HasPrefix(seg, ".") {
				return true
			}
		}
	}
	base := strings.ToLower(path.Base(cleanSlashPath))
	if _, ok := blockedStaticBasenames[base]; ok {
		return true
	}
	ext := strings.ToLower(path.Ext(base))
	if _, ok := blockedStaticExtensions[ext]; ok {
		return true
	}
	return false
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, f fs.File, info fs.FileInfo, relPath string) {
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		writeError(w, http.StatusInternalServerError, "failed to read static asset")
		return
	}
	modTime := info.ModTime()
	if strings.HasPrefix(relPath, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano()))
	} else if relPath == "index.html" {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		modTime = time.Time{}
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeContent(w, r, info.Name(), modTime, rs)
}

func parsePositiveQueryInt(r *http.Request, key string, fallback int) int {
	val := r.URL.Query().Get(key)
	if val == "" {
		return fallback
	}
	n, err := strconv.Atoi(val)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func sanitizedFilename(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r <= 0x20 || r == 0x7f || r == ':' || r == '/' || r == '\\' || r == '"' || r == '\'' || r == ';':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	res := strings.ReplaceAll(b.String(), "..", "_")
	res = strings.Trim(res, ". ")
	if res == "" {
		return "file"
	}
	return res
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

