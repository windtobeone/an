package config

import (
	"os"
	"strconv"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port             string
	ADBServerSocket  string
	ADBConnectAddr   string
	ScrcpyServerPath string
	StaticDir        string
	DefaultMaxSize   int
	DefaultBitRate   int
	DefaultMaxFPS    int
}

// Load reads environment variables with sensible defaults matching ARCHITECTURE.md.
func Load() Config {
	return Config{
		Port:             getEnv("PORT", "8080"),
		ADBServerSocket:  os.Getenv("ADB_SERVER_SOCKET"),
		ADBConnectAddr:   os.Getenv("ADB_CONNECT_ADDR"),
		ScrcpyServerPath: getEnv("SCRCPY_SERVER_PATH", "/app/scrcpy-server.jar"),
		StaticDir:        getEnv("STATIC_DIR", "/app/dist"),
		DefaultMaxSize:   getEnvInt("DEFAULT_MAX_SIZE", 1080),
		DefaultBitRate:   getEnvInt("DEFAULT_BIT_RATE", 4000000),
		DefaultMaxFPS:    getEnvInt("DEFAULT_MAX_FPS", 60),
	}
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

