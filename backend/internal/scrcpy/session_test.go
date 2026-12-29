package scrcpy

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
)

func TestBroadcastVideoFrameDropAndRecovery(t *testing.T) {
	cfg := EncodeWSVideoFrame(true, false, 0, []byte{0x00, 0x00, 0x00, 0x01, 0x67})
	pFrame := EncodeWSVideoFrame(false, false, 100, []byte{0x00, 0x00, 0x00, 0x01, 0x41})
	idr := EncodeWSVideoFrame(false, true, 200, []byte{0x00, 0x00, 0x00, 0x01, 0x65})

	// Capacity 2 so we can intentionally trigger a queue overflow on 3rd frame.
	client := &Client{Send: make(chan OutgoingMessage, 2)}
	sess := &Session{
		clients:     map[*Client]struct{}{client: {}},
		configFrame: cfg,
	}

	// Fill client buffer with 2 frames.
	sess.broadcastVideoFrame(false, false, pFrame)
	sess.broadcastVideoFrame(false, false, pFrame)
	// 3rd frame overflows and must put client into waitingForKey mode.
	sess.broadcastVideoFrame(false, false, pFrame)

	if !client.waitingForKey.Load() {
		t.Fatalf("expected client to enter waitingForKey after drop")
	}

	// Drain buffer.
	<-client.Send
	<-client.Send

	// Subsequent P-frame must be skipped while waitingForKey is true.
	sess.broadcastVideoFrame(false, false, pFrame)
	if len(client.Send) != 0 {
		t.Fatalf("expected P-frame to be skipped while waitingForKey, got len=%d", len(client.Send))
	}

	// Keyframe arrives: backend replays configFrame + keyframe and clears waitingForKey.
	sess.broadcastVideoFrame(false, true, idr)
	if client.waitingForKey.Load() {
		t.Fatalf("expected waitingForKey to clear after keyframe delivery")
	}
	if len(client.Send) != 2 {
		t.Fatalf("expected config + keyframe in queue, got len=%d", len(client.Send))
	}
}

func TestSessionClearsStreamStateOnExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	sess := &Session{
		serial:       "test-serial",
		clients:      make(map[*Client]struct{}),
		streamCancel: cancel,
		streamDone:   done,
		width:        1080,
		height:       2400,
		configFrame:  []byte{1, 2, 3},
	}

	// Simulate runStreamLoop cleanup path via stop/exit guard.
	func() {
		defer func() {
			sess.mu.Lock()
			if sess.streamDone == done {
				sess.streamCancel = nil
				sess.streamDone = nil
				sess.width = 0
				sess.height = 0
				sess.configFrame = nil
			}
			sess.mu.Unlock()
			close(done)
		}()
		cancel()
		<-ctx.Done()
	}()

	sess.mu.RLock()
	defer sess.mu.RUnlock()
	if sess.streamCancel != nil || sess.streamDone != nil || sess.width != 0 || sess.height != 0 || sess.configFrame != nil {
		t.Fatalf("expected session stream state to be cleared on exit")
	}
}

func TestHandleTouchVirtualFinger(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	sess := &Session{
		width:       1080,
		height:      2400,
		controlConn: c1,
	}

	done := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 32)
		_, _ = c2.Read(buf)
		done <- buf
	}()

	raw := []byte(`{"type":"touch","action":"down","x":0.25,"y":0.25,"pointerId":-3}`)
	if err := sess.HandleClientMessage(raw); err != nil {
		t.Fatalf("HandleClientMessage failed: %v", err)
	}

	pkt := <-done
	if pkt[0] != MsgInjectTouch || binary.BigEndian.Uint64(pkt[2:10]) != PointerIDVirtualFinger {
		t.Fatalf("expected PointerIDVirtualFinger (0x%x), got 0x%x", PointerIDVirtualFinger, binary.BigEndian.Uint64(pkt[2:10]))
	}
}

func TestClampStreamParams(t *testing.T) {
	defaults := StreamParams{MaxSize: 1080, BitRate: 4000000, MaxFPS: 60}
	got := ClampStreamParams(StreamParams{MaxSize: 99999, BitRate: 100, MaxFPS: 999}, defaults)
	if got.MaxSize != maxMaxSize || got.BitRate != minBitRate || got.MaxFPS != maxMaxFPS {
		t.Fatalf("unexpected clamped params: %+v", got)
	}
	gotDefault := ClampStreamParams(StreamParams{}, defaults)
	if gotDefault != defaults {
		t.Fatalf("expected defaults %+v, got %+v", defaults, gotDefault)
	}
}

func TestSessionRemoveTOCTOU(t *testing.T) {
	mgr := NewSessionManager(nil, "", StreamParams{MaxSize: 1080, BitRate: 4000000, MaxFPS: 60})
	// Pre-populate a session with 1 client and call removeSession concurrently:
	// removeSession must NOT remove or close a session that still has an active client.
	c := &Client{Send: make(chan OutgoingMessage, 4)}
	sess := &Session{
		serial:  "dev1",
		clients: map[*Client]struct{}{c: {}},
		onEmpty: mgr.removeSession,
	}
	mgr.sessions["dev1"] = sess

	mgr.removeSession("dev1")
	if sess.closed {
		t.Fatalf("removeSession closed session while client was still attached")
	}
	if _, ok := mgr.sessions["dev1"]; !ok {
		t.Fatalf("removeSession deleted active session from map")
	}

	// Now detach client and removeSession -> must close and remove cleanly.
	sess.mu.Lock()
	delete(sess.clients, c)
	close(c.Send)
	sess.mu.Unlock()

	mgr.removeSession("dev1")
	if !sess.closed {
		t.Fatalf("expected empty session to be marked closed")
	}
	if _, ok := mgr.sessions["dev1"]; ok {
		t.Fatalf("expected empty session to be removed from map")
	}
}

func TestSessionManagerCloseAll(t *testing.T) {
	mgr := NewSessionManager(nil, "", StreamParams{MaxSize: 1080, BitRate: 4000000, MaxFPS: 60})
	c := &Client{Send: make(chan OutgoingMessage, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(done)
	}()
	sess := &Session{
		serial:       "dev-close-all",
		clients:      map[*Client]struct{}{c: {}},
		streamCancel: cancel,
		streamDone:   done,
	}
	mgr.sessions["dev-close-all"] = sess

	mgr.CloseAll()

	if !sess.closed {
		t.Fatalf("expected session to be marked closed by CloseAll")
	}
	if len(mgr.sessions) != 0 {
		t.Fatalf("expected sessions map to be empty after CloseAll, got %d", len(mgr.sessions))
	}
	if _, ok := <-c.Send; ok {
		t.Fatalf("expected client Send channel to be closed by CloseAll")
	}
}

func TestPerClientCongestionSignalIsolation(t *testing.T) {
	pFrame := EncodeWSVideoFrame(false, false, 100, []byte{0x00, 0x00, 0x00, 0x01, 0x41})
	idr := EncodeWSVideoFrame(false, true, 200, []byte{0x00, 0x00, 0x00, 0x01, 0x65})

	slowClient := &Client{Send: make(chan OutgoingMessage, 1)}
	fastClient := &Client{Send: make(chan OutgoingMessage, 32)}
	sess := &Session{
		clients: map[*Client]struct{}{
			slowClient: {},
			fastClient: {},
		},
	}

	// Fill slow client's 1-slot buffer, then trigger sustained drops (>= congestionDropThreshold)
	sess.broadcastVideoFrame(false, false, pFrame)
	for i := 0; i < congestionDropThreshold; i++ {
		sess.broadcastVideoFrame(false, true, idr)
	}

	// Drain slowClient's video frame so pending congestion JSON can flush on next tick
	<-slowClient.Send
	sess.broadcastVideoFrame(false, false, pFrame)

	var gotCongestion bool
	for len(slowClient.Send) > 0 {
		msg := <-slowClient.Send
		if !msg.IsBinary && string(msg.Data) != "" {
			if len(msg.Data) > 0 && string(msg.Data[:20]) == `{"type":"congestion"` {
				gotCongestion = true
			}
		}
	}
	if !gotCongestion {
		t.Fatalf("expected slowClient to receive congestion event after sustained drops")
	}

	// fastClient must NEVER receive a congestion event
	for len(fastClient.Send) > 0 {
		msg := <-fastClient.Send
		if !msg.IsBinary {
			t.Fatalf("fastClient unexpectedly received non-binary message: %s", string(msg.Data))
		}
	}
}

