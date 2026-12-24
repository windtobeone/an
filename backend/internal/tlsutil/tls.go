package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnsureTLSCertificate loads a custom TLS keypair if configured, or loads/generates
// a persisted self-signed ECDSA P-256 certificate containing all local network interface
// IPs, localhost, hostname, and extraHosts as Subject Alternative Names (SANs).
func EnsureTLSCertificate(dataDir, certFile, keyFile string, autoSelfSigned bool, extraHosts []string) (tls.Certificate, string, error) {
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			return tls.Certificate{}, "", errors.New("TLS_CERT_FILE and TLS_KEY_FILE must both be set")
		}
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return tls.Certificate{}, "", fmt.Errorf("load custom TLS keypair: %w", err)
		}
		return cert, fmt.Sprintf("custom cert (%s)", certFile), nil
	}

	if !autoSelfSigned {
		return tls.Certificate{}, "", errors.New("TLS_LISTEN_ADDR requires TLS_CERT_FILE/TLS_KEY_FILE or AUTO_SELF_SIGNED_TLS=true")
	}

	certsDir := filepath.Join(dataDir, "certs")
	if err := os.MkdirAll(certsDir, 0o700); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create certs dir: %w", err)
	}
	autoCertPath := filepath.Join(certsDir, "server.crt")
	autoKeyPath := filepath.Join(certsDir, "server.key")

	if cert, err := loadValidSelfSigned(autoCertPath, autoKeyPath); err == nil {
		return cert, fmt.Sprintf("persisted self-signed cert (%s)", autoCertPath), nil
	}

	cert, err := generateSelfSignedCert(autoCertPath, autoKeyPath, extraHosts)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("generate self-signed cert: %w", err)
	}
	return cert, fmt.Sprintf("generated self-signed cert (%s)", autoCertPath), nil
}

func loadValidSelfSigned(certPath, keyPath string) (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, err
	}
	if len(cert.Certificate) == 0 {
		return tls.Certificate{}, errors.New("empty certificate chain")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, err
	}
	if time.Now().UTC().Add(7 * 24 * time.Hour).After(leaf.NotAfter) {
		return tls.Certificate{}, errors.New("certificate expiring soon")
	}
	return cert, nil
}

func generateSelfSignedCert(certPath, keyPath string, extraHosts []string) (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization: []string{"Android Web Debugger Self-Signed"},
			CommonName:   "android-web-debugger.local",
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	dnsSet := map[string]struct{}{"localhost": {}}
	ipSet := map[string]net.IP{
		"127.0.0.1": net.ParseIP("127.0.0.1"),
		"::1":       net.ParseIP("::1"),
	}

	if host, err := os.Hostname(); err == nil && host != "" {
		dnsSet[host] = struct{}{}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil {
				ipSet[ipNet.IP.String()] = ipNet.IP
			}
		}
	}
	for _, h := range extraHosts {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			ipSet[ip.String()] = ip
		} else {
			dnsSet[h] = struct{}{}
		}
	}

	for d := range dnsSet {
		tmpl.DNSNames = append(tmpl.DNSNames, d)
	}
	for _, ip := range ipSet {
		tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}

	return tls.X509KeyPair(certPEM, keyPEM)
}

