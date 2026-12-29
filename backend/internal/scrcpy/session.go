package scrcpy

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/local/android-web-debugger/internal/adb"
)

const (
	remoteScrcpyJar   = "/data/local/tmp/scrcpy-server.jar"
	maxActiveSessions = 16

	minMaxSize = 240
	maxMaxSize = 2560
	minBitRate = 250_000
	maxBitRate = 20_000_000
	minMaxFPS  = 1
	maxMaxFPS  = 120
)

// ErrTooManySessions is returned when the active device session limit is reached.
var ErrTooManySessions = errors.New("too many active device sessions")

// ClampStreamParams fills zero values from defaults and clamps parameters to safe bounds.
func ClampStreamParams(opts, defaults StreamParams) StreamParams {
	if opts.MaxSize <= 0 {
		opts.MaxSize = defaults.MaxSize
	}
	if opts.BitRate <= 0 {
		opts.BitRate = defaults.BitRate
	}
	if opts.MaxFPS <= 0 {
		opts.MaxFPS = defaults.MaxFPS
	}
	opts.MaxSize = clampInt(opts.MaxSize, minMaxSize, maxMaxSize)
	opts.BitRate = clampInt(opts.BitRate, minBitRate, maxBitRate)
	opts.MaxFPS = clampInt(opts.MaxFPS, minMaxFPS, maxMaxFPS)
	return opts
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// StreamParams configures scrcpy-server encoding settings.
type StreamParams struct {
	MaxSize int `json:"maxSize"`
	BitRate int `json:"bitRate"`
	MaxFPS  int `json:"maxFps"`
}

// SessionInfo is sent to WebSocket clients as a JSON `session` event.
type SessionInfo struct {
	Type       string `json:"type"`
	Serial     string `json:"serial"`
	DeviceName string `json:"deviceName"`
	Codec      string `json:"codec"`
	Width      uint32 `json:"width"`
	Height     uint32 `json:"height"`
}

// StatusEvent is sent to WebSocket clients as a JSON `status` event.
type StatusEvent struct {
	Type    string `json:"type"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// ClipboardEvent is sent to WebSocket clients when device clipboard changes.
type ClipboardEvent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// CongestionEvent is sent to a single WebSocket client when sustained outbound drops occur.
type CongestionEvent struct {
	Type          string `json:"type"`
	DroppedFrames int    `json:"droppedFrames"`
	WindowSec     int    `json:"windowSec"`
}

// ClientMessage represents an incoming JSON control message from the browser.
type ClientMessage struct {
	Type      string  `json:"type"`
	Action    string  `json:"action,omitempty"`
	Name      string  `json:"name,omitempty"`
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	PointerID *int64  `json:"pointerId,omitempty"`
	Buttons   uint32  `json:"buttons,omitempty"`
	HScroll   float32 `json:"hscroll,omitempty"`
	VScroll   float32 `json:"vscroll,omitempty"`
	Keycode   int32   `json:"keycode,omitempty"`
	Repeat    uint32  `json:"repeat,omitempty"`
	MetaState uint32  `json:"metastate,omitempty"`
	Text      string  `json:"text,omitempty"`
	Paste     *bool   `json:"paste,omitempty"`
	MaxSize   int     `json:"maxSize,omitempty"`
	BitRate   int     `json:"bitRate,omitempty"`
	MaxFPS    int     `json:"maxFps,omitempty"`
}

// OutgoingMessage represents either a JSON text frame or binary video frame for a WS client.
type OutgoingMessage struct {
	IsBinary bool
	Data     []byte
}

// Client represents one subscribed WebSocket viewer/controller.
type Client struct {
	Send              chan OutgoingMessage
	waitingForKey     atomic.Bool
	dropMu            sync.Mutex
	dropWindowStart   time.Time
	dropsInWindow     int
	lastCongestionAt  time.Time
	pendingCongestion atomic.Int32
}

// Session manages one active scrcpy-server process and its subscribed WebSocket clients.
type Session struct {
	serial  string
	adbMgr  *adb.Manager
	jarPath string
	params  StreamParams
	onEmpty func(serial string)

	startMu      sync.Mutex
	mu           sync.RWMutex
	clients      map[*Client]struct{}
	deviceName   string
	width        uint32
	height       uint32
	configFrame  []byte
	controlConn  net.Conn
	controlMu    sync.Mutex
	clipboardSeq atomic.Uint64
	lastResetNs  atomic.Int64
	streamCancel context.CancelFunc
	streamDone   chan struct{}
	idleTimer    *time.Timer
	closed       bool
}

// SessionManager coordinates per-device scrcpy sessions.
type SessionManager struct {
	adbMgr      *adb.Manager
	jarPath     string
	defaultOpts StreamParams

	mu       sync.Mutex
	sessions map[string]*Session
}

// NewSessionManager creates a SessionManager.
func NewSessionManager(adbMgr *adb.Manager, jarPath string, defaults StreamParams) *SessionManager {
	return &SessionManager{
		adbMgr:      adbMgr,
		jarPath:     jarPath,
		defaultOpts: defaults,
		sessions:    make(map[string]*Session),
	}
}

// HasCapacity reports whether another device session can be created or joined.
func (m *SessionManager) HasCapacity(serial string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[serial]; ok {
		return true
	}
	return len(m.sessions) < maxActiveSessions
}

// Subscribe attaches a WebSocket client to a device session, starting scrcpy-server if needed.
// Lock ordering is strictly m.mu -> sess.mu to eliminate idle-timer TOCTOU races.
func (m *SessionManager) Subscribe(serial string, opts StreamParams) (*Session, *Client, error) {
	opts = ClampStreamParams(opts, m.defaultOpts)

	m.mu.Lock()
	sess, ok := m.sessions[serial]
	created := false
	if ok {
		sess.mu.Lock()
		if sess.closed {
			sess.mu.Unlock()
			ok = false
		}
	}
	if !ok {
		if len(m.sessions) >= maxActiveSessions {
			m.mu.Unlock()
			return nil, nil, ErrTooManySessions
		}
		sess = &Session{
			serial:  serial,
			adbMgr:  m.adbMgr,
			jarPath: m.jarPath,
			params:  opts,
			clients: make(map[*Client]struct{}),
			onEmpty: m.removeSession,
		}
		m.sessions[serial] = sess
		sess.mu.Lock()
		created = true
	}

	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
		sess.idleTimer = nil
	}

	client := &Client{Send: make(chan OutgoingMessage, 128)}
	sess.clients[client] = struct{}{}

	needStart := created || sess.streamCancel == nil
	needResetVideo := false
	if !needStart {
		if sess.width > 0 && sess.height > 0 {
			client.waitingForKey.Store(true)
			enqueueJSON(client, SessionInfo{
				Type:       "session",
				Serial:     sess.serial,
				DeviceName: sess.deviceName,
				Codec:      "h264",
				Width:      sess.width,
				Height:     sess.height,
			})
			enqueueJSON(client, StatusEvent{Type: "status", State: "streaming"})
			if len(sess.configFrame) > 0 {
				cfgCopy := append([]byte(nil), sess.configFrame...)
				select {
				case client.Send <- OutgoingMessage{IsBinary: true, Data: cfgCopy}:
				default:
				}
			}
			needResetVideo = true
		} else {
			enqueueJSON(client, StatusEvent{Type: "status", State: "connecting", Message: "Starting scrcpy stream..."})
		}
	}

	sess.mu.Unlock()
	m.mu.Unlock()

	if needStart {
		sess.startStream()
	} else if needResetVideo {
		sess.requestResetVideoThrottled()
	}
	return sess, client, nil
}

// Unsubscribe detaches a WebSocket client from its session.
func (m *SessionManager) Unsubscribe(serial string, client *Client) {
	m.mu.Lock()
	sess, ok := m.sessions[serial]
	m.mu.Unlock()
	if !ok {
		return
	}
	sess.removeClient(client)
}

// CloseAll gracefully stops all active device sessions and closes subscribed client channels.
func (m *SessionManager) CloseAll() {
	m.mu.Lock()
	active := make([]*Session, 0, len(m.sessions))
	for serial, sess := range m.sessions {
		sess.mu.Lock()
		sess.closed = true
		if sess.idleTimer != nil {
			sess.idleTimer.Stop()
			sess.idleTimer = nil
		}
		for c := range sess.clients {
			delete(sess.clients, c)
			close(c.Send)
		}
		sess.mu.Unlock()
		active = append(active, sess)
		delete(m.sessions, serial)
	}
	m.mu.Unlock()

	for _, sess := range active {
		sess.stopStream()
	}
}

func (m *SessionManager) removeSession(serial string) {
	m.mu.Lock()
	sess, ok := m.sessions[serial]
	if !ok {
		m.mu.Unlock()
		return
	}
	sess.mu.Lock()
	if len(sess.clients) > 0 || sess.closed {
		sess.mu.Unlock()
		m.mu.Unlock()
		return
	}
	sess.closed = true
	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
		sess.idleTimer = nil
	}
	delete(m.sessions, serial)
	sess.mu.Unlock()
	m.mu.Unlock()

	sess.stopStream()
}

func (s *Session) removeClient(client *Client) {
	s.mu.Lock()
	if _, ok := s.clients[client]; ok {
		delete(s.clients, client)
		close(client.Send)
	}
	empty := len(s.clients) == 0 && !s.closed
	if empty && s.idleTimer == nil {
		serial := s.serial
		onEmpty := s.onEmpty
		s.idleTimer = time.AfterFunc(2*time.Second, func() {
			if onEmpty != nil {
				onEmpty(serial)
			}
		})
	}
	s.mu.Unlock()
}

func (s *Session) stopStream() {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	cancel := s.streamCancel
	done := s.streamDone
	s.streamCancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *Session) startStream() {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	oldCancel := s.streamCancel
	oldDone := s.streamDone
	s.streamCancel = nil
	s.streamDone = nil
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldDone != nil {
		<-oldDone
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.streamCancel = cancel
	s.streamDone = done
	s.width = 0
	s.height = 0
	s.configFrame = nil
	params := s.params
	s.mu.Unlock()

	s.broadcastJSON(StatusEvent{Type: "status", State: "connecting", Message: "Launching scrcpy-server on device..."})
	go s.runStreamLoop(ctx, done, params)
}

func (s *Session) runStreamLoop(ctx context.Context, done chan struct{}, params StreamParams) {
	defer func() {
		s.mu.Lock()
		if s.streamDone == done {
			s.streamCancel = nil
			s.streamDone = nil
			s.width = 0
			s.height = 0
			s.configFrame = nil
		}
		s.mu.Unlock()
		close(done)
	}()

	if err := s.adbMgr.Push(ctx, s.serial, s.jarPath, remoteScrcpyJar); err != nil {
		if ctx.Err() == nil {
			s.broadcastStatusError("adb push scrcpy-server failed: " + err.Error())
		}
		return
	}

	scid := randomSCID()
	socketName := "scrcpy_" + scid

	cmd, logPipe, err := s.adbMgr.StartScrcpyServer(ctx, s.serial, remoteScrcpyJar, adb.ScrcpyLaunchOpts{
		SCID:    scid,
		MaxSize: params.MaxSize,
		BitRate: params.BitRate,
		MaxFPS:  params.MaxFPS,
	})
	if err != nil {
		if ctx.Err() == nil {
			s.broadcastStatusError(err.Error())
		}
		return
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	go logScrcpyOutput(s.serial, logPipe)

	videoConn, controlConn, err := s.connectSockets(ctx, socketName)
	if err != nil {
		if ctx.Err() == nil {
			s.broadcastStatusError("connect scrcpy sockets failed: " + err.Error())
		}
		return
	}
	defer videoConn.Close()
	defer func() {
		s.controlMu.Lock()
		if s.controlConn == controlConn {
			s.controlConn = nil
		}
		s.controlMu.Unlock()
		_ = controlConn.Close()
	}()

	stopConnCh := make(chan struct{})
	defer close(stopConnCh)
	go func() {
		select {
		case <-ctx.Done():
			_ = videoConn.Close()
			_ = controlConn.Close()
		case <-stopConnCh:
		}
	}()

	s.controlMu.Lock()
	s.controlConn = controlConn
	s.controlMu.Unlock()

	// Read upstream device messages from controlConn (clipboard updates, acks).
	go s.readDeviceMessages(ctx, controlConn)

	deviceName, codecID, err := ReadDeviceMeta(videoConn)
	if err != nil {
		if ctx.Err() == nil {
			s.broadcastStatusError("read device metadata failed: " + err.Error())
		}
		return
	}
	if codecID != CodecIDH264 {
		s.broadcastStatusError(fmt.Sprintf("unsupported codec id: 0x%08x", codecID))
		return
	}

	s.mu.Lock()
	s.deviceName = deviceName
	s.mu.Unlock()

	hdrBuf := make([]byte, PacketHeaderSize)
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := io.ReadFull(videoConn, hdrBuf); err != nil {
			if ctx.Err() == nil {
				s.broadcastJSON(StatusEvent{Type: "status", State: "stopped", Message: "Video stream ended: " + err.Error()})
			}
			return
		}

		hdr, err := ParsePacketHeader(hdrBuf)
		if err != nil {
			s.broadcastStatusError(err.Error())
			return
		}

		if hdr.IsSession {
			s.mu.Lock()
			s.width = hdr.Width
			s.height = hdr.Height
			s.configFrame = nil
			for c := range s.clients {
				c.waitingForKey.Store(true)
			}
			s.mu.Unlock()

			s.broadcastJSON(SessionInfo{
				Type:       "session",
				Serial:     s.serial,
				DeviceName: deviceName,
				Codec:      "h264",
				Width:      hdr.Width,
				Height:     hdr.Height,
			})
			s.broadcastJSON(StatusEvent{Type: "status", State: "streaming"})
			continue
		}

		if hdr.PayloadSize == 0 || hdr.PayloadSize > 32*1024*1024 {
			s.broadcastStatusError(fmt.Sprintf("invalid packet payload size: %d", hdr.PayloadSize))
			return
		}

		payload := make([]byte, hdr.PayloadSize)
		if _, err := io.ReadFull(videoConn, payload); err != nil {
			if ctx.Err() == nil {
				s.broadcastJSON(StatusEvent{Type: "status", State: "stopped", Message: "Video payload read ended: " + err.Error()})
			}
			return
		}

		wsFrame := EncodeWSVideoFrame(hdr.IsConfig, hdr.IsKeyFrame, hdr.PTS, payload)
		if hdr.IsConfig {
			s.mu.Lock()
			s.configFrame = append([]byte(nil), wsFrame...)
			s.mu.Unlock()
		}

		s.broadcastVideoFrame(hdr.IsConfig, hdr.IsKeyFrame, wsFrame)
	}
}

func (s *Session) readDeviceMessages(ctx context.Context, conn net.Conn) {
	for {
		if ctx.Err() != nil {
			return
		}
		msg, err := ReadDeviceMessage(conn)
		if err != nil {
			return
		}
		if msg.Type == DeviceMsgClipboard && msg.Text != "" {
			log.Printf("[scrcpy:%s] device clipboard updated (len=%d)", s.serial, len(msg.Text))
			s.broadcastJSON(ClipboardEvent{
				Type: "clipboard",
				Text: msg.Text,
			})
		}
	}
}

func (s *Session) connectSockets(ctx context.Context, socketName string) (net.Conn, net.Conn, error) {
	var videoConn net.Conn
	var lastErr error

	for attempt := 0; attempt < 50; attempt++ {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		conn, err := s.adbMgr.DialDeviceLocalAbstract(ctx, s.serial, socketName)
		if err == nil {
			// scrcpy-server writes 1 dummy byte on the first accepted socket
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			dummy := make([]byte, 1)
			if _, rerr := io.ReadFull(conn, dummy); rerr == nil {
				_ = conn.SetReadDeadline(time.Time{})
				videoConn = conn
				break
			} else {
				_ = conn.Close()
				lastErr = rerr
			}
		} else {
			lastErr = err
		}

		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if videoConn == nil {
		return nil, nil, fmt.Errorf("timeout waiting for scrcpy video socket (%v)", lastErr)
	}

	controlConn, err := s.adbMgr.DialDeviceLocalAbstract(ctx, s.serial, socketName)
	if err != nil {
		_ = videoConn.Close()
		return nil, nil, fmt.Errorf("dial control socket: %w", err)
	}
	if tc, ok := controlConn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	return videoConn, controlConn, nil
}

func randomSCID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "12345678"
	}
	// scrcpy expects positive 31-bit hex scid in some builds; mask top bit to be safe.
	b[0] &= 0x7f
	return hex.EncodeToString(b)
}

func logScrcpyOutput(serial string, r io.ReadCloser) {
	defer r.Close()
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		log.Printf("[scrcpy-server:%s] %s", serial, scanner.Text())
	}
}
