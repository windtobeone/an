package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/local/android-web-debugger/internal/adb"
	"github.com/local/android-web-debugger/internal/config"
	"github.com/local/android-web-debugger/internal/scrcpy"
)

type fakeADB struct {
	devices []adb.Device
}

func (f *fakeADB) Version(context.Context) (string, error) {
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

func TestHealthAndDevicesEndpoints(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{StaticDir: staticDir, DefaultMaxSize: 1080, DefaultBitRate: 4000000, DefaultMaxFPS: 60}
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

