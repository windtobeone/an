package adb

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Device represents an Android device discovered by ADB.
type Device struct {
	Serial    string `json:"serial"`
	State     string `json:"state"`
	Model     string `json:"model"`
	Product   string `json:"product"`
	Transport string `json:"transport"`
}

// ScrcpyLaunchOpts configures scrcpy-server launch parameters.
type ScrcpyLaunchOpts struct {
	SCID    string
	MaxSize int
	BitRate int
	MaxFPS  int
}

// Manager wraps adb CLI and ADB smartsocket tunnel operations.
type Manager struct {
	adbSocket string
	adbBin    string
}

// NewManager creates an ADB Manager optionally targeting an external ADB_SERVER_SOCKET.
func NewManager(adbSocket string) *Manager {
	return &Manager{
		adbSocket: strings.TrimSpace(adbSocket),
		adbBin:    "adb",
	}
}

// SocketAddress returns the configured ADB server socket string (or default).
func (m *Manager) SocketAddress() string {
	if m.adbSocket == "" {
		return "tcp:127.0.0.1:5037"
	}
	return m.adbSocket
}

func (m *Manager) tcpAddr() string {
	addr := m.SocketAddress()
	addr = strings.TrimPrefix(addr, "tcp:")
	if addr == "" {
		return "127.0.0.1:5037"
	}
	return addr
}

func (m *Manager) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.adbBin, args...)
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ADB_SERVER_SOCKET=") {
			continue
		}
		env = append(env, kv)
	}
	if m.adbSocket != "" {
		env = append(env, "ADB_SERVER_SOCKET="+m.adbSocket)
	}
	cmd.Env = env
	return cmd
}

func (m *Manager) runOutput(ctx context.Context, args ...string) (string, error) {
	cmd := m.command(ctx, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return text, fmt.Errorf("adb %s failed: %w (%s)", strings.Join(args, " "), err, text)
		}
		return "", fmt.Errorf("adb %s failed: %w", strings.Join(args, " "), err)
	}
	return text, nil
}

// Version returns the adb CLI version string.
func (m *Manager) Version(ctx context.Context) (string, error) {
	out, err := m.runOutput(ctx, "version")
	if err != nil {
		return "", err
	}
	firstLine, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(firstLine), nil
}

// EnsureServer ensures the local adb server is running when using local ADB.
func (m *Manager) EnsureServer(ctx context.Context) error {
	if m.adbSocket != "" {
		return nil
	}
	_, err := m.runOutput(ctx, "start-server")
	return err
}

// ListDevices returns all devices visible to `adb devices -l`.
func (m *Manager) ListDevices(ctx context.Context) ([]Device, error) {
	out, err := m.runOutput(ctx, "devices", "-l")
	if err != nil {
		return nil, err
	}
	return ParseDevicesOutput(out), nil
}

// ParseDevicesOutput parses `adb devices -l` stdout into Device records.
func ParseDevicesOutput(out string) []Device {
	devices := make([]Device, 0)
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		serial := fields[0]
		state := fields[1]
		dev := Device{
			Serial:    serial,
			State:     state,
			Transport: "usb",
		}
		if strings.Contains(serial, ":") {
			dev.Transport = "tcp"
		}
		for _, kv := range fields[2:] {
			k, v, ok := strings.Cut(kv, ":")
			if !ok {
				continue
			}
			switch k {
			case "model":
				dev.Model = v
			case "product":
				dev.Product = v
			}
		}
		devices = append(devices, dev)
	}
	return devices
}

// Connect connects to a wireless ADB target (`host:port`).
func (m *Manager) Connect(ctx context.Context, address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", fmt.Errorf("address is required")
	}
	out, err := m.runOutput(ctx, "connect", address)
	if err != nil {
		return out, err
	}
	lower := strings.ToLower(out)
	if strings.Contains(lower, "failed") || strings.Contains(lower, "unable") || strings.Contains(lower, "cannot") {
		return out, fmt.Errorf("%s", out)
	}
	return out, nil
}

// Disconnect disconnects a wireless ADB target.
func (m *Manager) Disconnect(ctx context.Context, address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", fmt.Errorf("address is required")
	}
	return m.runOutput(ctx, "disconnect", address)
}

var ipRegex = regexp.MustCompile(`\b((?:[0-9]{1,3}\.){3}[0-9]{1,3})\b`)

// EnableTCPIP switches a USB-connected device to TCP/IP debugging and returns its Wi-Fi IP.
func (m *Manager) EnableTCPIP(ctx context.Context, serial string, port int) (string, error) {
	if port <= 0 {
		port = 5555
	}
	ipOut, _ := m.runOutput(ctx, "-s", serial, "shell", "ip", "-o", "-4", "addr", "show", "wlan0")
	deviceIP := ""
	if matches := ipRegex.FindAllString(ipOut, -1); len(matches) > 0 {
		deviceIP = matches[0]
	}
	if _, err := m.runOutput(ctx, "-s", serial, "tcpip", strconv.Itoa(port)); err != nil {
		return "", err
	}
	return deviceIP, nil
}

// Push copies a local file to the Android device.
func (m *Manager) Push(ctx context.Context, serial, localPath, remotePath string) error {
	_, err := m.runOutput(ctx, "-s", serial, "push", localPath, remotePath)
	return err
}

// PushFile copies a local file to the Android device and returns adb output.
func (m *Manager) PushFile(ctx context.Context, serial, localPath, remotePath string) (string, error) {
	return m.runOutput(ctx, "-s", serial, "push", localPath, remotePath)
}

// InstallAPK installs or updates an APK on the Android device (`adb install -r -d`).
func (m *Manager) InstallAPK(ctx context.Context, serial, localAPKPath string) (string, error) {
	return m.runOutput(ctx, "-s", serial, "install", "-r", "-d", localAPKPath)
}

// StartLogcat streams `adb logcat -v time -T <tail>` stdout.
func (m *Manager) StartLogcat(ctx context.Context, serial string, tail int) (*exec.Cmd, io.ReadCloser, error) {
	if tail <= 0 {
		tail = 200
	}
	cmd := m.command(ctx, "-s", serial, "logcat", "-v", "time", "-T", strconv.Itoa(tail))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("failed to start logcat: %w", err)
	}
	return cmd, stdout, nil
}

// ClearLogcat clears the device logcat ring buffer (`adb logcat -c`).
func (m *Manager) ClearLogcat(ctx context.Context, serial string) error {
	_, err := m.runOutput(ctx, "-s", serial, "logcat", "-c")
	return err
}

// Screencap captures a PNG screenshot directly via `adb exec-out screencap -p`.
func (m *Manager) Screencap(ctx context.Context, serial string) ([]byte, error) {
	cmd := m.command(ctx, "-s", serial, "exec-out", "screencap", "-p")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("screencap failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// StartScrcpyServer starts scrcpy-server v5.0.1 via app_process on the device.
func (m *Manager) StartScrcpyServer(ctx context.Context, serial string, remoteJar string, opts ScrcpyLaunchOpts) (*exec.Cmd, io.ReadCloser, error) {
	serverCmd := fmt.Sprintf(
		"CLASSPATH=%s app_process / com.genymobile.scrcpy.Server 5.0.1 scid=%s log_level=info video=true audio=false control=true tunnel_forward=true video_codec=h264 send_device_meta=true send_frame_meta=true send_dummy_byte=true send_stream_meta=true clipboard_autosync=true stay_awake=true video_codec_options=i-frame-interval=2,max-bframes=0 max_size=%d video_bit_rate=%d max_fps=%d",
		remoteJar,
		opts.SCID,
		opts.MaxSize,
		opts.BitRate,
		opts.MaxFPS,
	)
	cmd := m.command(ctx, "-s", serial, "shell", serverCmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("failed to start scrcpy-server: %w", err)
	}
	return cmd, stdout, nil
}

// DialDeviceLocalAbstract connects directly through the ADB server smartsocket
// to `localabstract:<socketName>` on the target device, avoiding host port-forward races.
func (m *Manager) DialDeviceLocalAbstract(ctx context.Context, serial, socketName string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", m.tcpAddr())
	if err != nil {
		return nil, fmt.Errorf("dial adb server %s: %w", m.tcpAddr(), err)
	}

	if err := adbSendCommand(conn, "host:transport:"+serial); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := adbSendCommand(conn, "localabstract:"+socketName); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func adbSendCommand(conn net.Conn, payload string) error {
	frame := fmt.Sprintf("%04x%s", len(payload), payload)
	if _, err := io.WriteString(conn, frame); err != nil {
		return fmt.Errorf("write adb cmd %q: %w", payload, err)
	}
	status := make([]byte, 4)
	if _, err := io.ReadFull(conn, status); err != nil {
		return fmt.Errorf("read adb status for %q: %w", payload, err)
	}
	switch string(status) {
	case "OKAY":
		return nil
	case "FAIL":
		lenHex := make([]byte, 4)
		if _, err := io.ReadFull(conn, lenHex); err != nil {
			return fmt.Errorf("adb FAIL for %q", payload)
		}
		n, err := strconv.ParseInt(string(lenHex), 16, 32)
		if err != nil || n <= 0 || n > 4096 {
			return fmt.Errorf("adb FAIL for %q", payload)
		}
		msg := make([]byte, n)
		_, _ = io.ReadFull(conn, msg)
		return fmt.Errorf("adb FAIL (%s): %s", payload, string(msg))
	default:
		return fmt.Errorf("unexpected adb status %q for %q", string(status), payload)
	}
}

