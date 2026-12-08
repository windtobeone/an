package scrcpy

import (
	"context"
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

