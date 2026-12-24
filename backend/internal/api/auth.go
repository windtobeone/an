package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName     = "awd_session"
	sessionCookieTTL      = 24 * time.Hour
	loginRateWindow       = 5 * time.Minute
	loginMaxFailures      = 10
	loginLimiterMaxIPs    = 1024
	sessionPurposeContext = "awd-session-cookie-v1"
)

type authGuard struct {
	authRequired   bool
	tokenDigest    [32]byte
	cookieSignKey  []byte
	allowedOrigins map[string]struct{}
	trustedProxies []netip.Prefix
	limiter        *ipRateLimiter
}

func newAuthGuard(token string, allowUnauth bool, allowedOrigins, trustedProxyCIDRs []string) *authGuard {
	required := token != "" || !allowUnauth
	var digest [32]byte
	var signKey []byte
	if token != "" {
		digest = sha256.Sum256([]byte(token))
		mac := hmac.New(sha256.New, []byte(token))
		mac.Write([]byte(sessionPurposeContext))
		signKey = mac.Sum(nil)
	}

	origins := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		if norm := normalizeOrigin(o); norm != "" {
			origins[norm] = struct{}{}
		}
	}

	return &authGuard{
		authRequired:   required,
		tokenDigest:    digest,
		cookieSignKey:  signKey,
		allowedOrigins: origins,
		trustedProxies: parseCIDRs(trustedProxyCIDRs),
		limiter:        newIPRateLimiter(loginMaxFailures, loginRateWindow, loginLimiterMaxIPs),
	}
}

func (a *authGuard) verifyToken(candidate string) bool {
	if !a.authRequired || len(a.cookieSignKey) == 0 {
		return false
	}
	candDigest := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(a.tokenDigest[:], candDigest[:]) == 1
}

func (a *authGuard) isAuthenticated(r *http.Request) bool {
	if !a.authRequired {
		return true
	}
	if len(a.cookieSignKey) == 0 {
		return false
	}

	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		if bearer, ok := strings.CutPrefix(authz, "Bearer "); ok {
			if a.verifyToken(strings.TrimSpace(bearer)) {
				return true
			}
		}
	}

	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if a.verifySessionCookieValue(c.Value, time.Now()) {
			return true
		}
	}
	return false
}

func (a *authGuard) issueSessionCookie(w http.ResponseWriter, r *http.Request) error {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	exp := time.Now().Add(sessionCookieTTL).Unix()
	payload := fmt.Sprintf("v1:%d:%s", exp, hex.EncodeToString(nonce))

	mac := hmac.New(sha256.New, a.cookieSignKey)
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	value := payload + "." + sig

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   a.isRequestHTTPS(r),
		MaxAge:   int(sessionCookieTTL.Seconds()),
	})
	return nil
}

func (a *authGuard) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   a.isRequestHTTPS(r),
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

func (a *authGuard) verifySessionCookieValue(val string, now time.Time) bool {
	payload, sigB64, ok := strings.Cut(val, ".")
	if !ok || payload == "" || sigB64 == "" {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, a.cookieSignKey)
	mac.Write([]byte(payload))
	expected := mac.Sum(nil)
	if !hmac.Equal(sig, expected) {
		return false
	}

	parts := strings.Split(payload, ":")
	if len(parts) != 3 || parts[0] != "v1" {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || now.Unix() > expUnix {
		return false
	}
	return true
}

func (a *authGuard) isTrustedProxy(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range a.trustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (a *authGuard) remoteAddrIP(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// clientIP resolves real client IP from X-Forwarded-For right-to-left,
// stripping only explicitly trusted reverse proxy CIDRs.
func (a *authGuard) clientIP(r *http.Request) string {
	remoteIP, ok := a.remoteAddrIP(r)
	if !ok {
		return r.RemoteAddr
	}
	if !a.isTrustedProxy(remoteIP) {
		return remoteIP.String()
	}

	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return remoteIP.String()
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		raw := strings.TrimSpace(parts[i])
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			return remoteIP.String()
		}
		ip = ip.Unmap()
		if !a.isTrustedProxy(ip) {
			return ip.String()
		}
	}
	return remoteIP.String()
}

func (a *authGuard) isRequestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if remoteIP, ok := a.remoteAddrIP(r); ok && a.isTrustedProxy(remoteIP) {
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			return true
		}
	}
	return false
}

// checkWebSocketOrigin prevents CSWSH by requiring same-origin or explicit allowlist match.
func (a *authGuard) checkWebSocketOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Non-browser clients omit Origin; browser upgrades always send Origin.
		return true
	}
	normOrigin := normalizeOrigin(origin)
	if normOrigin == "" {
		return false
	}
	if _, ok := a.allowedOrigins[normOrigin]; ok {
		return true
	}

	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	reqHost := r.Host
	if remoteIP, ok := a.remoteAddrIP(r); ok && a.isTrustedProxy(remoteIP) {
		if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			// Take first host if comma-separated
			if first, _, found := strings.Cut(xfh, ","); found {
				reqHost = strings.TrimSpace(first)
			} else {
				reqHost = xfh
			}
		}
	}

	return strings.EqualFold(canonicalHostPort(u.Scheme, u.Host), canonicalHostPort(u.Scheme, reqHost))
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme + "://" + strings.ToLower(canonicalHostPort(scheme, u.Host))
}

func canonicalHostPort(scheme, hostport string) string {
	hostport = strings.TrimSpace(hostport)
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return strings.ToLower(hostport)
	}
	scheme = strings.ToLower(scheme)
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return strings.ToLower(host)
	}
	return strings.ToLower(net.JoinHostPort(host, port))
}

func parseCIDRs(list []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
			continue
		}
		if ip, err := netip.ParseAddr(item); err == nil {
			ip = ip.Unmap()
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
		}
	}
	return out
}

type rateEntry struct {
	failures int
	resetAt  time.Time
}

type ipRateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	maxEntries  int
	entries     map[string]*rateEntry
}

func newIPRateLimiter(maxFailures int, window time.Duration, maxEntries int) *ipRateLimiter {
	return &ipRateLimiter{
		maxFailures: maxFailures,
		window:      window,
		maxEntries:  maxEntries,
		entries:     make(map[string]*rateEntry),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.entries[ip]
	if !ok {
		return true
	}
	if now.After(e.resetAt) {
		delete(l.entries, ip)
		return true
	}
	return e.failures < l.maxFailures
}

func (l *ipRateLimiter) recordFailure(ip string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if e, ok := l.entries[ip]; ok {
		if now.After(e.resetAt) {
			e.failures = 1
			e.resetAt = now.Add(l.window)
		} else {
			e.failures++
		}
		return
	}

	if len(l.entries) >= l.maxEntries {
		// Evict expired entries first; if still full, evict earliest-expiring entry.
		var oldestKey string
		var oldestTime time.Time
		for k, v := range l.entries {
			if now.After(v.resetAt) {
				delete(l.entries, k)
			} else if oldestKey == "" || v.resetAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.resetAt
			}
		}
		if len(l.entries) >= l.maxEntries && oldestKey != "" {
			delete(l.entries, oldestKey)
		}
	}

	l.entries[ip] = &rateEntry{
		failures: 1,
		resetAt:  now.Add(l.window),
	}
}

func (l *ipRateLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}

