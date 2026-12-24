package scrcpy

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestParsePacketHeaderSession(t *testing.T) {
	hdr := make([]byte, PacketHeaderSize)
	hdr[0] = 0x80
	hdr[3] = 0x01
	binary.BigEndian.PutUint32(hdr[4:8], 1080)
	binary.BigEndian.PutUint32(hdr[8:12], 2400)

	got, err := ParsePacketHeader(hdr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.IsSession || !got.ClientResized || got.Width != 1080 || got.Height != 2400 {
		t.Fatalf("unexpected parsed session header: %+v", got)
	}
}

func TestParsePacketHeaderMedia(t *testing.T) {
	hdr := make([]byte, PacketHeaderSize)
	ptsFlags := PacketFlagKeyFrame | 123456
	binary.BigEndian.PutUint64(hdr[0:8], ptsFlags)
	binary.BigEndian.PutUint32(hdr[8:12], 4096)

	got, err := ParsePacketHeader(hdr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.IsSession || got.IsConfig || !got.IsKeyFrame || got.PTS != 123456 || got.PayloadSize != 4096 {
		t.Fatalf("unexpected parsed media header: %+v", got)
	}
}

func TestReadDeviceMeta(t *testing.T) {
	var buf bytes.Buffer
	name := make([]byte, DeviceNameFieldLen)
	copy(name, "Xiaomi 14")
	buf.Write(name)

	codec := make([]byte, 4)
	binary.BigEndian.PutUint32(codec, CodecIDH264)
	buf.Write(codec)

	gotName, gotCodec, err := ReadDeviceMeta(&buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotName != "Xiaomi 14" || gotCodec != CodecIDH264 {
		t.Fatalf("got (%q, 0x%x), want (%q, 0x%x)", gotName, gotCodec, "Xiaomi 14", CodecIDH264)
	}
}

func TestEncodeTouchAndKeycode(t *testing.T) {
	touch := EncodeTouch(MotionActionDown, PointerIDGenericFinger, 540, 1200, 1080, 2400, 1.0, 0, 0)
	if len(touch) != 32 || touch[0] != MsgInjectTouch || touch[1] != MotionActionDown {
		t.Fatalf("unexpected touch frame: len=%d type=%d", len(touch), touch[0])
	}
	if binary.BigEndian.Uint16(touch[22:24]) != 0xffff {
		t.Fatalf("expected full pressure 0xffff, got 0x%x", binary.BigEndian.Uint16(touch[22:24]))
	}

	vfTouch := EncodeTouch(MotionActionMove, PointerIDVirtualFinger, 200, 400, 1080, 2400, 1.0, 0, 0)
	if binary.BigEndian.Uint64(vfTouch[2:10]) != PointerIDVirtualFinger {
		t.Fatalf("expected PointerIDVirtualFinger, got 0x%x", binary.BigEndian.Uint64(vfTouch[2:10]))
	}

	key := EncodeKeycode(KeyActionDown, 4, 0, 0)
	if len(key) != 14 || key[0] != MsgInjectKeycode || binary.BigEndian.Uint32(key[2:6]) != 4 {
		t.Fatalf("unexpected keycode frame: %x", key)
	}
}

func TestEncodeSetClipboardUTF8(t *testing.T) {
	msg := EncodeSetClipboard(7, true, "你好Xiaomi")
	if msg[0] != MsgSetClipboard || msg[9] != 1 {
		t.Fatalf("unexpected clipboard header: %x", msg[:14])
	}
	textLen := binary.BigEndian.Uint32(msg[10:14])
	if string(msg[14:14+textLen]) != "你好Xiaomi" {
		t.Fatalf("unexpected clipboard payload: %q", string(msg[14:14+textLen]))
	}
}

func TestEncodeWSVideoFrame(t *testing.T) {
	payload := []byte{0x00, 0x00, 0x00, 0x01, 0x65}
	frame := EncodeWSVideoFrame(false, true, 999, payload)
	if len(frame) != 9+len(payload) {
		t.Fatalf("unexpected len: %d", len(frame))
	}
	if frame[0] != WSFlagKeyFrame || binary.BigEndian.Uint64(frame[1:9]) != 999 {
		t.Fatalf("unexpected frame header: %x", frame[:9])
	}
}

func TestReadDeviceMessage(t *testing.T) {
	var buf bytes.Buffer
	// 1) Clipboard message: type=0 + uint32 len + "验证码1234"
	text := "验证码1234"
	buf.WriteByte(DeviceMsgClipboard)
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(text)))
	buf.Write(lenBuf)
	buf.WriteString(text)

	// 2) Ack clipboard: type=1 + uint64 seq=42
	buf.WriteByte(DeviceMsgAckClipboard)
	seqBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, 42)
	buf.Write(seqBuf)

	msg1, err := ReadDeviceMessage(&buf)
	if err != nil || msg1.Type != DeviceMsgClipboard || msg1.Text != text {
		t.Fatalf("unexpected clipboard msg: %+v err=%v", msg1, err)
	}

	msg2, err := ReadDeviceMessage(&buf)
	if err != nil || msg2.Type != DeviceMsgAckClipboard || msg2.Sequence != 42 {
		t.Fatalf("unexpected ack msg: %+v err=%v", msg2, err)
	}
}

func TestClampFloatNaN(t *testing.T) {
	nan := float32(math.NaN())
	if got := clampFloat(nan, -1.0, 1.0); got != 0 {
		t.Fatalf("clampFloat(NaN, -1, 1) = %v, want 0", got)
	}
	if got := clampFloat(nan, 0.0, 1.0); got != 0 {
		t.Fatalf("clampFloat(NaN, 0, 1) = %v, want 0", got)
	}
	if got := floatToU16FP(nan); got != 0 {
		t.Fatalf("floatToU16FP(NaN) = %d, want 0", got)
	}
	if got := floatToI16FP(nan); got != 0 {
		t.Fatalf("floatToI16FP(NaN) = %d, want 0", got)
	}
}

