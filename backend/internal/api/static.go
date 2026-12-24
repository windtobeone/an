package api

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/local/android-web-debugger/internal/webui"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self' ws: wss:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

var (
	tailscaleCGNATPrefix    = netip.MustParsePrefix("100.64.0.0/10")
	blockedStaticExtensions = map[string]struct{}{
		".map": {}, ".env": {}, ".pem": {}, ".key": {}, ".crt": {},
		".p12": {}, ".pfx": {}, ".sqlite": {}, ".sqlite3": {}, ".db": {},
		".bak": {}, ".orig": {}, ".swp": {}, ".log": {},
	}
	blockedStaticBasenames = map[string]struct{}{
		"stats.json":        {},
		"package.json":      {},
		"package-lock.json": {},
	}
	nonSPAStaticExtensions = map[string]struct{}{
		".js": {}, ".mjs": {}, ".cjs": {}, ".css": {}, ".wasm": {},
		".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".svg": {},
		".ico": {}, ".webp": {}, ".woff": {}, ".woff2": {}, ".ttf": {},
		".eot": {}, ".otf": {}, ".json": {}, ".xml": {}, ".txt": {},
	}
)

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) handleInternalTLSAsk(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	remoteIP, ok := h.auth.remoteAddrIP(r)
	if !ok || (!remoteIP.IsLoopback() && !h.auth.isTrustedProxy(remoteIP)) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}

	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	domain = strings.TrimPrefix(domain, "[")
	domain = strings.TrimSuffix(domain, "]")
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || len(domain) > 255 || strings.ContainsAny(domain, " \t\r\n/\\") {
		writeError(w, http.StatusForbidden, "invalid domain")
		return
	}

	if h.isTLSAllowedHost(domain) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	}
	writeError(w, http.StatusForbidden, "domain not permitted")
}

func (h *Handler) isTLSAllowedHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if _, ok := h.tlsAllowedHosts[host]; ok {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || tailscaleCGNATPrefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *Handler) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	reqPath := r.URL.Path
	if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") ||
		reqPath == "/ws" || strings.HasPrefix(reqPath, "/ws/") ||
		reqPath == "/internal" || strings.HasPrefix(reqPath, "/internal/") {
		writeError(w, http.StatusNotFound, "endpoint not found")
		return
	}

	cleanSlashPath := path.Clean("/" + reqPath)
	if isBlockedStaticPath(reqPath, cleanSlashPath) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	staticFS := h.resolveStaticFS()
	if staticFS == nil {
		writeError(w, http.StatusNotFound, "frontend build not found")
		return
	}

	relPath := strings.TrimPrefix(cleanSlashPath, "/")
	if relPath == "" {
		relPath = "index.html"
	}

	if fs.ValidPath(relPath) {
		if f, err := staticFS.Open(relPath); err == nil {
			info, statErr := f.Stat()
			if statErr == nil && !info.IsDir() {
				serveStaticFile(w, r, f, info, relPath)
				return
			}
			_ = f.Close()
		}
	}

	// Never SPA-fallback missing hashed assets or explicit static file extensions.
	if relPath == "assets" || strings.HasPrefix(relPath, "assets/") {
		writeError(w, http.StatusNotFound, "asset not found")
		return
	}
	if _, isAssetExt := nonSPAStaticExtensions[strings.ToLower(path.Ext(relPath))]; isAssetExt {
		writeError(w, http.StatusNotFound, "asset not found")
		return
	}

	// SPA fallback to index.html for client-side routes.
	indexFile, err := staticFS.Open("index.html")
	if err != nil {
		writeError(w, http.StatusNotFound, "frontend build not found")
		return
	}
	info, err := indexFile.Stat()
	if err != nil || info.IsDir() {
		_ = indexFile.Close()
		writeError(w, http.StatusNotFound, "frontend build not found")
		return
	}
	serveStaticFile(w, r, indexFile, info, "index.html")
}

func (h *Handler) resolveStaticFS() fs.FS {
	if h.cfg.StaticDir != "" {
		if info, err := os.Stat(filepath.Join(h.cfg.StaticDir, "index.html")); err == nil && !info.IsDir() {
			return os.DirFS(h.cfg.StaticDir)
		}
	}
	if embedded, ok := webui.DistFS(); ok {
		return embedded
	}
	return nil
}

func isBlockedStaticPath(rawPath, cleanSlashPath string) bool {
	for _, p := range []string{rawPath, cleanSlashPath} {
		for _, seg := range strings.Split(p, "/") {
			if seg == "" {
				continue
			}
			if strings.HasPrefix(seg, ".") {
				return true
			}
		}
	}
	base := strings.ToLower(path.Base(cleanSlashPath))
	if _, ok := blockedStaticBasenames[base]; ok {
		return true
	}
	ext := strings.ToLower(path.Ext(base))
	if _, ok := blockedStaticExtensions[ext]; ok {
		return true
	}
	return false
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, f fs.File, info fs.FileInfo, relPath string) {
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		writeError(w, http.StatusInternalServerError, "failed to read static asset")
		return
	}
	modTime := info.ModTime()
	if strings.HasPrefix(relPath, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano()))
	} else if relPath == "index.html" {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		modTime = time.Time{}
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeContent(w, r, info.Name(), modTime, rs)
}

