package scrcpy

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	DeviceNameFieldLen = 64
	PacketHeaderSize   = 12

	CodecIDH264 uint32 = 0x68323634 // "h264"

	PacketFlagSession  uint64 = 1 << 63
	PacketFlagConfig   uint64 = 1 << 62
	PacketFlagKeyFrame uint64 = 1 << 61
	PacketPTSMask      uint64 = PacketFlagKeyFrame - 1

	// Control message types (scrcpy v5.0.1 control_msg.h)
	MsgInjectKeycode           uint8 = 0
	MsgInjectText              uint8 = 1
	MsgInjectTouch             uint8 = 2
	MsgInjectScroll            uint8 = 3
	MsgBackOrScreenOn          uint8 = 4
	MsgExpandNotificationPanel uint8 = 5
	MsgExpandSettingsPanel     uint8 = 6
	MsgCollapsePanels          uint8 = 7
	MsgGetClipboard            uint8 = 8
	MsgSetClipboard            uint8 = 9
	MsgSetDisplayPower         uint8 = 10
	MsgRotateDevice            uint8 = 11
	MsgResetVideo              uint8 = 17

	// Pointer IDs
	PointerIDMouse         uint64 = ^uint64(0) // -1
	PointerIDGenericFinger uint64 = ^uint64(1) // -2
	PointerIDVirtualFinger uint64 = ^uint64(2) // -3

	// Android MotionEvent actions
	MotionActionDown uint8 = 0
	MotionActionUp   uint8 = 1
	MotionActionMove uint8 = 2

	// Android KeyEvent actions
	KeyActionDown uint8 = 0
	KeyActionUp   uint8 = 1

	// WebSocket binary frame flags (Server -> Client)
	WSFlagConfig   uint8 = 0x01
	WSFlagKeyFrame uint8 = 0x02

	MaxInjectTextBytes     = 300
	MaxClipboardTextBytes  = (1 << 18) - 14

	// Device -> Client messages (scrcpy v5.0.1 device_msg.h)
	DeviceMsgClipboard    uint8 = 0
	DeviceMsgAckClipboard uint8 = 1
	DeviceMsgUHIDOutput   uint8 = 2
	DeviceMsgMaxSize            = 1 << 18
)

// DeviceMessage represents a parsed upstream message from scrcpy-server on controlSocket.
type DeviceMessage struct {
	Type     uint8
	Text     string
	Sequence uint64
}

// PacketHeader represents a decoded 12-byte scrcpy video stream header.
type PacketHeader struct {
	IsSession     bool
	ClientResized bool
	Width         uint32
	Height        uint32
	IsConfig      bool
	IsKeyFrame    bool
	PTS           uint64
	PayloadSize   uint32
}

// ReadDeviceMeta reads the 64-byte device name and 4-byte codec ID.
func ReadDeviceMeta(r io.Reader) (deviceName string, codecID uint32, err error) {
	nameBuf := make([]byte, DeviceNameFieldLen)
	if _, err := io.ReadFull(r, nameBuf); err != nil {
		return "", 0, fmt.Errorf("read device name: %w", err)
	}
	name := strings.TrimRight(string(nameBuf), "\x00")
	if idx := strings.IndexByte(name, 0); idx >= 0 {
		name = name[:idx]
	}

	codecBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, codecBuf); err != nil {
		return "", 0, fmt.Errorf("read codec id: %w", err)
	}
	codecID = binary.BigEndian.Uint32(codecBuf)
	return name, codecID, nil
}

// ParsePacketHeader decodes a 12-byte scrcpy v5.0.1 stream header.
func ParsePacketHeader(buf []byte) (PacketHeader, error) {
	if len(buf) < PacketHeaderSize {
		return PacketHeader{}, fmt.Errorf("header too short: %d", len(buf))
	}
	if buf[0]&0x80 != 0 {
		return PacketHeader{
			IsSession:     true,
			ClientResized: (buf[3] & 0x01) != 0,
			Width:         binary.BigEndian.Uint32(buf[4:8]),
			Height:        binary.BigEndian.Uint32(buf[8:12]),
		}, nil
	}

	ptsFlags := binary.BigEndian.Uint64(buf[0:8])
	size := binary.BigEndian.Uint32(buf[8:12])
	return PacketHeader{
		IsSession:   false,
		IsConfig:    (ptsFlags & PacketFlagConfig) != 0,
		IsKeyFrame:  (ptsFlags & PacketFlagKeyFrame) != 0,
		PTS:         ptsFlags & PacketPTSMask,
		PayloadSize: size,
	}, nil
}

// EncodeWSVideoFrame builds the 9-byte header + Annex-B H.264 payload sent to WebSocket clients.
func EncodeWSVideoFrame(isConfig, isKeyFrame bool, pts uint64, payload []byte) []byte {
	frame := make([]byte, 9+len(payload))
	var flags uint8
	if isConfig {
		flags |= WSFlagConfig
	}
	if isKeyFrame {
		flags |= WSFlagKeyFrame
	}
	frame[0] = flags
	binary.BigEndian.PutUint64(frame[1:9], pts)
	copy(frame[9:], payload)
	return frame
}

// EncodeKeycode serializes SC_CONTROL_MSG_TYPE_INJECT_KEYCODE (14 bytes).
func EncodeKeycode(action uint8, keycode int32, repeat, metastate uint32) []byte {
	buf := make([]byte, 14)
	buf[0] = MsgInjectKeycode
	buf[1] = action
	binary.BigEndian.PutUint32(buf[2:6], uint32(keycode))
	binary.BigEndian.PutUint32(buf[6:10], repeat)
	binary.BigEndian.PutUint32(buf[10:14], metastate)
	return buf
}

// EncodeText serializes SC_CONTROL_MSG_TYPE_INJECT_TEXT (5 + len bytes).
func EncodeText(text string) []byte {
	truncated := truncateUTF8(text, MaxInjectTextBytes)
	buf := make([]byte, 5+len(truncated))
	buf[0] = MsgInjectText
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(truncated)))
	copy(buf[5:], truncated)
	return buf
}

// EncodeTouch serializes SC_CONTROL_MSG_TYPE_INJECT_TOUCH_EVENT (32 bytes).
func EncodeTouch(action uint8, pointerID uint64, x, y int32, width, height uint16, pressure float32, actionButton, buttons uint32) []byte {
	buf := make([]byte, 32)
	buf[0] = MsgInjectTouch
	buf[1] = action
	binary.BigEndian.PutUint64(buf[2:10], pointerID)
	binary.BigEndian.PutUint32(buf[10:14], uint32(x))
	binary.BigEndian.PutUint32(buf[14:18], uint32(y))
	binary.BigEndian.PutUint16(buf[18:20], width)
	binary.BigEndian.PutUint16(buf[20:22], height)
	binary.BigEndian.PutUint16(buf[22:24], floatToU16FP(pressure))
	binary.BigEndian.PutUint32(buf[24:28], actionButton)
	binary.BigEndian.PutUint32(buf[28:32], buttons)
	return buf
}

// EncodeScroll serializes SC_CONTROL_MSG_TYPE_INJECT_SCROLL_EVENT (21 bytes).
func EncodeScroll(x, y int32, width, height uint16, hscroll, vscroll float32, buttons uint32) []byte {
	buf := make([]byte, 21)
	buf[0] = MsgInjectScroll
	binary.BigEndian.PutUint32(buf[1:5], uint32(x))
	binary.BigEndian.PutUint32(buf[5:9], uint32(y))
	binary.BigEndian.PutUint16(buf[9:11], width)
	binary.BigEndian.PutUint16(buf[11:13], height)

	hNorm := clampFloat(hscroll/16.0, -1.0, 1.0)
	vNorm := clampFloat(vscroll/16.0, -1.0, 1.0)
	binary.BigEndian.PutUint16(buf[13:15], uint16(floatToI16FP(hNorm)))
	binary.BigEndian.PutUint16(buf[15:17], uint16(floatToI16FP(vNorm)))
	binary.BigEndian.PutUint32(buf[17:21], buttons)
	return buf
}

// EncodeBackOrScreenOn serializes SC_CONTROL_MSG_TYPE_BACK_OR_SCREEN_ON (2 bytes).
func EncodeBackOrScreenOn(action uint8) []byte {
	return []byte{MsgBackOrScreenOn, action}
}

// EncodeSetClipboard serializes SC_CONTROL_MSG_TYPE_SET_CLIPBOARD (14 + len bytes).
func EncodeSetClipboard(sequence uint64, paste bool, text string) []byte {
	truncated := truncateUTF8(text, MaxClipboardTextBytes)
	buf := make([]byte, 14+len(truncated))
	buf[0] = MsgSetClipboard
	binary.BigEndian.PutUint64(buf[1:9], sequence)
	if paste {
		buf[9] = 1
	}
	binary.BigEndian.PutUint32(buf[10:14], uint32(len(truncated)))
	copy(buf[14:], truncated)
	return buf
}

// EncodeSetDisplayPower serializes SC_CONTROL_MSG_TYPE_SET_DISPLAY_POWER (2 bytes).
func EncodeSetDisplayPower(on bool) []byte {
	var flag uint8
	if on {
		flag = 1
	}
	return []byte{MsgSetDisplayPower, flag}
}

// EncodeSimpleControl serializes single-byte control messages (expand/collapse/rotate/reset_video).
func EncodeSimpleControl(msgType uint8) []byte {
	return []byte{msgType}
}

// ReadDeviceMessage reads and deserializes one scrcpy v5.0.1 device message from controlSocket.
func ReadDeviceMessage(r io.Reader) (DeviceMessage, error) {
	var typeBuf [1]byte
	if _, err := io.ReadFull(r, typeBuf[:]); err != nil {
		return DeviceMessage{}, err
	}

	msg := DeviceMessage{Type: typeBuf[0]}
	switch msg.Type {
	case DeviceMsgClipboard:
		var lenBuf [4]byte
		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			return DeviceMessage{}, err
		}
		n := binary.BigEndian.Uint32(lenBuf[:])
		if n > DeviceMsgMaxSize-5 {
			return DeviceMessage{}, fmt.Errorf("clipboard message too large: %d", n)
		}
		buf := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(r, buf); err != nil {
				return DeviceMessage{}, err
			}
		}
		msg.Text = string(buf)
		return msg, nil
	case DeviceMsgAckClipboard:
		var seqBuf [8]byte
		if _, err := io.ReadFull(r, seqBuf[:]); err != nil {
			return DeviceMessage{}, err
		}
		msg.Sequence = binary.BigEndian.Uint64(seqBuf[:])
		return msg, nil
	case DeviceMsgUHIDOutput:
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return DeviceMessage{}, err
		}
		size := binary.BigEndian.Uint16(hdr[2:4])
		if size > 0 {
			discard := make([]byte, size)
			if _, err := io.ReadFull(r, discard); err != nil {
				return DeviceMessage{}, err
			}
		}
		return msg, nil
	default:
		return DeviceMessage{}, fmt.Errorf("unknown device message type: %d", msg.Type)
	}
}

func clampFloat(v, minVal, maxVal float32) float32 {
	if math.IsNaN(float64(v)) {
		if minVal > 0 {
			return minVal
		}
		if maxVal < 0 {
			return maxVal
		}
		return 0
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func floatToU16FP(f float32) uint16 {
	f = clampFloat(f, 0.0, 1.0)
	u := uint32(f * float32(0x10000))
	if u >= 0xffff {
		return 0xffff
	}
	return uint16(u)
}

func floatToI16FP(f float32) int16 {
	f = clampFloat(f, -1.0, 1.0)
	i := int32(math.Trunc(float64(f) * float64(0x8000)))
	if i >= 0x7fff {
		return 0x7fff
	}
	if i <= -0x8000 {
		return -0x8000
	}
	return int16(i)
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

