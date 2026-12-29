package scrcpy

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"time"
)

// HandleClientMessage translates browser JSON commands into scrcpy control packets or stream restarts.
func (s *Session) HandleClientMessage(raw []byte) error {
	var msg ClientMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return fmt.Errorf("invalid control JSON: %w", err)
	}

	switch msg.Type {
	case "touch":
		return s.handleTouch(msg)
	case "scroll":
		return s.handleScroll(msg)
	case "key":
		action := KeyActionDown
		if msg.Action == "up" {
			action = KeyActionUp
		}
		return s.writeControl(EncodeKeycode(action, msg.Keycode, msg.Repeat, msg.MetaState))
	case "text":
		if msg.Text == "" {
			return nil
		}
		if isASCII(msg.Text) && len(msg.Text) <= MaxInjectTextBytes {
			return s.writeControl(EncodeText(msg.Text))
		}
		seq := s.clipboardSeq.Add(1)
		return s.writeControl(EncodeSetClipboard(seq, true, msg.Text))
	case "clipboard":
		seq := s.clipboardSeq.Add(1)
		paste := true
		if msg.Paste != nil {
			paste = *msg.Paste
		}
		log.Printf("[scrcpy:%s] clipboard msg len=%d paste=%v", s.serial, len(msg.Text), paste)
		return s.writeControl(EncodeSetClipboard(seq, paste, msg.Text))
	case "action":
		return s.handleAction(msg.Name)
	case "config":
		s.mu.Lock()
		next := s.params
		if msg.MaxSize > 0 {
			next.MaxSize = msg.MaxSize
		}
		if msg.BitRate > 0 {
			next.BitRate = msg.BitRate
		}
		if msg.MaxFPS > 0 {
			next.MaxFPS = msg.MaxFPS
		}
		s.params = ClampStreamParams(next, s.params)
		s.mu.Unlock()
		s.startStream()
		return nil
	default:
		return fmt.Errorf("unknown client message type: %q", msg.Type)
	}
}

func (s *Session) handleTouch(msg ClientMessage) error {
	s.mu.RLock()
	w, h := s.width, s.height
	s.mu.RUnlock()
	if w == 0 || h == 0 {
		return nil
	}

	var action uint8
	var pressure float32
	switch msg.Action {
	case "down":
		action = MotionActionDown
		pressure = 1.0
	case "move":
		action = MotionActionMove
		pressure = 1.0
	case "up":
		action = MotionActionUp
		pressure = 0.0
	default:
		return fmt.Errorf("invalid touch action: %q", msg.Action)
	}

	pointerID := PointerIDGenericFinger
	if msg.PointerID != nil {
		pointerID = uint64(*msg.PointerID)
	}

	px := clampCoord(msg.X, w)
	py := clampCoord(msg.Y, h)
	return s.writeControl(EncodeTouch(action, pointerID, px, py, uint16(w), uint16(h), pressure, 0, msg.Buttons))
}

func (s *Session) handleScroll(msg ClientMessage) error {
	s.mu.RLock()
	w, h := s.width, s.height
	s.mu.RUnlock()
	if w == 0 || h == 0 {
		return nil
	}
	px := clampCoord(msg.X, w)
	py := clampCoord(msg.Y, h)
	return s.writeControl(EncodeScroll(px, py, uint16(w), uint16(h), msg.HScroll, msg.VScroll, msg.Buttons))
}

func (s *Session) handleAction(name string) error {
	switch name {
	case "back":
		if err := s.writeControl(EncodeBackOrScreenOn(KeyActionDown)); err != nil {
			return err
		}
		return s.writeControl(EncodeBackOrScreenOn(KeyActionUp))
	case "home":
		return s.tapKeycode(3) // KEYCODE_HOME
	case "recents":
		return s.tapKeycode(187) // KEYCODE_APP_SWITCH
	case "power":
		return s.tapKeycode(26) // KEYCODE_POWER
	case "volume_up":
		return s.tapKeycode(24) // KEYCODE_VOLUME_UP
	case "volume_down":
		return s.tapKeycode(25) // KEYCODE_VOLUME_DOWN
	case "rotate":
		return s.writeControl(EncodeSimpleControl(MsgRotateDevice))
	case "screen_off":
		return s.writeControl(EncodeSetDisplayPower(false))
	case "screen_on":
		return s.writeControl(EncodeSetDisplayPower(true))
	case "expand_notifications":
		return s.writeControl(EncodeSimpleControl(MsgExpandNotificationPanel))
	case "collapse_panels":
		return s.writeControl(EncodeSimpleControl(MsgCollapsePanels))
	case "reset_video":
		return s.writeControl(EncodeSimpleControl(MsgResetVideo))
	default:
		return fmt.Errorf("unknown action: %q", name)
	}
}

func (s *Session) tapKeycode(keycode int32) error {
	if err := s.writeControl(EncodeKeycode(KeyActionDown, keycode, 0, 0)); err != nil {
		return err
	}
	return s.writeControl(EncodeKeycode(KeyActionUp, keycode, 0, 0))
}

func (s *Session) writeControl(payload []byte) error {
	s.controlMu.Lock()
	conn := s.controlConn
	if conn == nil {
		s.controlMu.Unlock()
		return nil
	}
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := conn.Write(payload)
	s.controlMu.Unlock()
	return err
}

const (
	congestionWindow         = 10 * time.Second
	congestionDropThreshold  = 6
	congestionNotifyCooldown = 15 * time.Second
)

func (c *Client) recordDrop(now time.Time) {
	c.dropMu.Lock()
	if c.dropWindowStart.IsZero() || now.Sub(c.dropWindowStart) > congestionWindow {
		c.dropWindowStart = now
		c.dropsInWindow = 1
	} else {
		c.dropsInWindow++
	}
	if c.dropsInWindow >= congestionDropThreshold &&
		(c.lastCongestionAt.IsZero() || now.Sub(c.lastCongestionAt) >= congestionNotifyCooldown) {
		c.pendingCongestion.Store(int32(c.dropsInWindow))
		c.dropsInWindow = 0
		c.dropWindowStart = now
		c.lastCongestionAt = now
	}
	c.dropMu.Unlock()
}

func (c *Client) flushPendingCongestion() {
	drops := c.pendingCongestion.Load()
	if drops <= 0 {
		return
	}
	data, err := json.Marshal(CongestionEvent{
		Type:          "congestion",
		DroppedFrames: int(drops),
		WindowSec:     int(congestionWindow / time.Second),
	})
	if err != nil {
		c.pendingCongestion.Store(0)
		return
	}
	select {
	case c.Send <- OutgoingMessage{IsBinary: false, Data: data}:
		c.pendingCongestion.Store(0)
	default:
	}
}

// broadcastVideoFrame fans out video frames while protecting each client's
// H.264 reference chain: if a client drops any frame due to backpressure, it
// skips subsequent delta frames until a fresh keyframe arrives.
func (s *Session) broadcastVideoFrame(isConfig, isKeyFrame bool, data []byte) {
	needReset := false
	now := time.Now()

	s.mu.RLock()
	configFrame := s.configFrame
	for c := range s.clients {
		c.flushPendingCongestion()

		if isConfig {
			select {
			case c.Send <- OutgoingMessage{IsBinary: true, Data: data}:
			default:
				c.waitingForKey.Store(true)
				c.recordDrop(now)
				needReset = true
			}
			continue
		}

		if c.waitingForKey.Load() {
			if !isKeyFrame {
				continue
			}
			// Ensure client has latest SPS/PPS before accepting the recovery IDR frame.
			if len(configFrame) > 0 {
				if cap(c.Send)-len(c.Send) < 2 {
					c.recordDrop(now)
					needReset = true
					continue
				}
				select {
				case c.Send <- OutgoingMessage{IsBinary: true, Data: configFrame}:
				default:
					c.recordDrop(now)
					needReset = true
					continue
				}
			}
			select {
			case c.Send <- OutgoingMessage{IsBinary: true, Data: data}:
				c.waitingForKey.Store(false)
			default:
				c.recordDrop(now)
				needReset = true
			}
			continue
		}

		select {
		case c.Send <- OutgoingMessage{IsBinary: true, Data: data}:
		default:
			c.waitingForKey.Store(true)
			c.recordDrop(now)
			needReset = true
		}
	}
	s.mu.RUnlock()

	if needReset {
		s.requestResetVideoThrottled()
	}
}

func (s *Session) requestResetVideoThrottled() {
	now := time.Now().UnixNano()
	prev := s.lastResetNs.Load()
	if now-prev < int64(2500*time.Millisecond) {
		return
	}
	if s.lastResetNs.CompareAndSwap(prev, now) {
		_ = s.writeControl(EncodeSimpleControl(MsgResetVideo))
	}
}

func (s *Session) broadcastJSON(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.RLock()
	for c := range s.clients {
		select {
		case c.Send <- OutgoingMessage{IsBinary: false, Data: data}:
		default:
		}
	}
	s.mu.RUnlock()
}

func enqueueJSON(c *Client, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case c.Send <- OutgoingMessage{IsBinary: false, Data: data}:
	default:
	}
}

func (s *Session) broadcastStatusError(msg string) {
	log.Printf("[scrcpy:%s] error: %s", s.serial, msg)
	s.broadcastJSON(StatusEvent{Type: "status", State: "error", Message: msg})
}

func clampCoord(norm float64, maxDim uint32) int32 {
	if math.IsNaN(norm) || norm < 0 {
		norm = 0
	} else if norm > 1 {
		norm = 1
	}
	px := int32(math.Round(norm * float64(maxDim)))
	if px >= int32(maxDim) {
		px = int32(maxDim) - 1
	}
	if px < 0 {
		px = 0
	}
	return px
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] < 0x20 {
			return false
		}
	}
	return true
}

