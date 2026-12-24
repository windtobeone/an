package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	defaultTrustedProxyCIDRs    = "127.0.0.0/8,::1/128,172.16.0.0/12,10.0.0.0/8,192.168.0.0/16"
	defaultADBConnectAllowCIDRs = "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port                 string
	ListenAddr           string
	TLSListenAddr        string
	AutoSelfSignedTLS    bool
	TLSCertFile          string
	TLSKeyFile           string
	TLSExtraHosts        []string
	DataDir              string
	AuthToken            string
	AllowUnauthenticated bool
	AllowedOrigins       []string
	TLSAllowedHosts      []string
	TrustedProxyCIDRs    []string
	ADBConnectAllowCIDRs []string
	ADBServerSocket      string
	ADBConnectAddr       string
	ScrcpyServerPath     string
	StaticDir            string
	DefaultMaxSize       int
	DefaultBitRate       int
	DefaultMaxFPS        int
}

// Load reads environment variables with sensible defaults matching ARCHITECTURE.md.
func Load() Config {
	return Config{
		Port:                 getEnv("PORT", "8080"),
		ListenAddr:           strings.TrimSpace(os.Getenv("LISTEN_ADDR")),
		TLSListenAddr:        strings.TrimSpace(os.Getenv("TLS_LISTEN_ADDR")),
		AutoSelfSignedTLS:    strings.EqualFold(strings.TrimSpace(os.Getenv("AUTO_SELF_SIGNED_TLS")), "true"),
		TLSCertFile:          strings.TrimSpace(os.Getenv("TLS_CERT_FILE")),
		TLSKeyFile:           strings.TrimSpace(os.Getenv("TLS_KEY_FILE")),
		TLSExtraHosts:        splitCSV(os.Getenv("TLS_EXTRA_HOSTS")),
		DataDir:              defaultDataDir(),
		AuthToken:            strings.TrimSpace(os.Getenv("AUTH_TOKEN")),
		AllowUnauthenticated: strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_UNAUTHENTICATED")), "true"),
		AllowedOrigins:       splitCSV(os.Getenv("ALLOWED_ORIGINS")),
		TLSAllowedHosts:      splitCSV(os.Getenv("TLS_ALLOWED_HOSTS")),
		TrustedProxyCIDRs:    splitCSV(getEnv("TRUSTED_PROXY_CIDRS", defaultTrustedProxyCIDRs)),
		ADBConnectAllowCIDRs: splitCSV(getEnv("ADB_CONNECT_ALLOW_CIDRS", defaultADBConnectAllowCIDRs)),
		ADBServerSocket:      os.Getenv("ADB_SERVER_SOCKET"),
		ADBConnectAddr:       os.Getenv("ADB_CONNECT_ADDR"),
		ScrcpyServerPath:     defaultScrcpyServerPath(),
		StaticDir:            strings.TrimSpace(os.Getenv("STATIC_DIR")),
		DefaultMaxSize:       getEnvInt("DEFAULT_MAX_SIZE", 1080),
		DefaultBitRate:       getEnvInt("DEFAULT_BIT_RATE", 4000000),
		DefaultMaxFPS:        getEnvInt("DEFAULT_MAX_FPS", 60),
	}
}

// EffectiveListenAddr returns LISTEN_ADDR when explicitly set, otherwise ":<PORT>".
func (c Config) EffectiveListenAddr() string {
	if c.ListenAddr != "" {
		return c.ListenAddr
	}
	port := c.Port
	if port == "" {
		port = "8080"
	}
	return ":" + port
}

// Validate enforces fail-closed security configuration at startup.
func (c Config) Validate() error {
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("TLS_CERT_FILE and TLS_KEY_FILE must both be set")
	}
	if c.TLSListenAddr != "" && !c.AutoSelfSignedTLS && c.TLSCertFile == "" {
		return errors.New("TLS_LISTEN_ADDR requires AUTO_SELF_SIGNED_TLS=true or TLS_CERT_FILE/TLS_KEY_FILE")
	}
	if c.AuthToken == "" {
		if !c.AllowUnauthenticated {
			return errors.New("AUTH_TOKEN is required (min 16 bytes); set AUTH_TOKEN or explicitly set ALLOW_UNAUTHENTICATED=true for isolated local dev")
		}
		return nil
	}
	if len(c.AuthToken) < 16 {
		return errors.New("AUTH_TOKEN must be at least 16 bytes")
	}
	return nil
}

func defaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("DATA_DIR")); v != "" {
		return v
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".android-web-debugger")
	}
	return filepath.Join(os.TempDir(), "android-web-debugger")
}

func defaultScrcpyServerPath() string {
	if v := strings.TrimSpace(os.Getenv("SCRCPY_SERVER_PATH")); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), "scrcpy-server.jar")
		if _, err := os.Stat(sibling); err == nil {
			return sibling
		}
	}
	for _, cand := range []string{
		"/app/scrcpy-server.jar",
		"/usr/local/share/android-web-debugger/scrcpy-server.jar",
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return "/app/scrcpy-server.jar"
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
