package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validSerialPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// ValidateSerial rejects empty, flag-like (-...), or malformed ADB device serials.
func ValidateSerial(serial string) error {
	if !validSerialPattern.MatchString(serial) {
		return errors.New("invalid device serial format")
	}
	return nil
}

// ValidateADBDisconnectAddress verifies syntax (`host:port`) and prevents CLI option injection.
func ValidateADBDisconnectAddress(raw string) (string, error) {
	addr, _, _, err := parseHostPortSafe(raw)
	if err != nil {
		return "", err
	}
	return addr, nil
}

// ValidateADBConnectAddress verifies `host:port` syntax and blocks SSRF targets
// (loopback, link-local/cloud metadata, IPv4-mapped IPv6 bypasses, multicast, or IPs outside allowCIDRs).
func ValidateADBConnectAddress(ctx context.Context, raw string, allowCIDRs []netip.Prefix) (string, error) {
	addr, host, _, err := parseHostPortSafe(raw)
	if err != nil {
		return "", err
	}

	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	if lowerHost == "localhost" ||
		strings.HasSuffix(lowerHost, ".localhost") ||
		lowerHost == "host.docker.internal" ||
		lowerHost == "metadata.google.internal" {
		return "", errors.New("target host is not allowed")
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		if err := validateConnectIP(ip, allowCIDRs); err != nil {
			return "", err
		}
		return addr, nil
	}

	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	ips, err := net.DefaultResolver.LookupNetIP(resolveCtx, "ip", host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("cannot resolve target host %q", host)
	}
	for _, ip := range ips {
		if err := validateConnectIP(ip, allowCIDRs); err != nil {
			return "", err
		}
	}
	return addr, nil
}

func parseHostPortSafe(raw string) (normalized, host string, port int, err error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return "", "", 0, errors.New("address is required")
	}
	if strings.HasPrefix(addr, "-") {
		return "", "", 0, errors.New("address must not start with '-'")
	}
	for _, r := range addr {
		if r <= 0x20 || r == 0x7f {
			return "", "", 0, errors.New("address contains invalid whitespace or control characters")
		}
	}

	h, portStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil || h == "" {
		return "", "", 0, errors.New("address must be in host:port format")
	}
	if strings.HasPrefix(h, "-") {
		return "", "", 0, errors.New("host must not start with '-'")
	}
	p, convErr := strconv.Atoi(portStr)
	if convErr != nil || p < 1 || p > 65535 {
		return "", "", 0, errors.New("port must be between 1 and 65535")
	}
	return net.JoinHostPort(h, strconv.Itoa(p)), h, p, nil
}

func validateConnectIP(ip netip.Addr, allowCIDRs []netip.Prefix) error {
	ip = ip.Unmap()
	if !ip.IsValid() ||
		ip.IsLoopback() ||
		ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsInterfaceLocalMulticast() {
		return fmt.Errorf("target IP %s is blocked by security policy", ip.String())
	}

	if len(allowCIDRs) > 0 {
		for _, prefix := range allowCIDRs {
			if prefix.Contains(ip) {
				return nil
			}
		}
		return fmt.Errorf("target IP %s is outside ADB_CONNECT_ALLOW_CIDRS", ip.String())
	}
	return nil
}

