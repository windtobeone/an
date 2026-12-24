package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/local/android-web-debugger/internal/adb"
	"github.com/local/android-web-debugger/internal/api"
	"github.com/local/android-web-debugger/internal/config"
	"github.com/local/android-web-debugger/internal/scrcpy"
)

func main() {
	if os.Getenv("ADB_SERVER_SOCKET") == "" {
		_ = os.Unsetenv("ADB_SERVER_SOCKET")
	}
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("[startup] configuration error: %v", err)
	}
	if cfg.AllowUnauthenticated && cfg.AuthToken == "" {
		log.Printf("[startup] WARNING: running with ALLOW_UNAUTHENTICATED=true; restrict access to trusted local network only")
	}
	adbMgr := adb.NewManager(cfg.ADBServerSocket)

	initCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := adbMgr.EnsureServer(initCtx); err != nil {
		log.Printf("[startup] adb start-server warning: %v", err)
	}
	if cfg.ADBConnectAddr != "" {
		out, err := adbMgr.Connect(initCtx, cfg.ADBConnectAddr)
		if err != nil {
			log.Printf("[startup] adb connect %s warning: %v", cfg.ADBConnectAddr, err)
		} else {
			log.Printf("[startup] adb connect %s: %s", cfg.ADBConnectAddr, out)
		}
	}
	cancel()

	sessions := scrcpy.NewSessionManager(adbMgr, cfg.ScrcpyServerPath, scrcpy.StreamParams{
		MaxSize: cfg.DefaultMaxSize,
		BitRate: cfg.DefaultBitRate,
		MaxFPS:  cfg.DefaultMaxFPS,
	})
	handler := api.NewHandler(cfg, adbMgr, sessions)

	listenAddr := cfg.EffectiveListenAddr()
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           handler.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	staticDesc := cfg.StaticDir
	if staticDesc == "" {
		staticDesc = "embedded"
	}

	go func() {
		log.Printf("[server] listening on %s (adbSocket=%s, static=%s, scrcpyJar=%s)", listenAddr, adbMgr.SocketAddress(), staticDesc, cfg.ScrcpyServerPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[server] fatal: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("[server] shutting down...")
	sessions.CloseAll()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
}

