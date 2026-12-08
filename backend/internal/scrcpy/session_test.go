package scrcpy

import (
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

