package transport

import (
	"net/http"
	"net/netip"
	"strings"
)

// clientKey names the client for the rate limits. For IPv6 that is the /64
// network, because one client usually has all of its addresses.
func clientKey(r *http.Request, trustProxy bool) string {
	addr := clientIP(r, trustProxy)
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// clientIP returns the address of the connection. If that belongs to a trusted
// proxy, it returns the address that the proxy has seen: the last entry, because
// the client itself can send all entries before it.
func clientIP(r *http.Request, trustProxy bool) netip.Addr {
	if trustProxy {
		if addr, err := netip.ParseAddr(lastForwarded(r, "X-Forwarded-For")); err == nil {
			return addr.Unmap().WithZone("")
		}
	}
	// If this fails, all such clients share the zero address and its limits.
	addrPort, _ := netip.ParseAddrPort(r.RemoteAddr)
	return addrPort.Addr().Unmap().WithZone("")
}

// lastForwarded returns the last entry of a list header, over all of its lines.
func lastForwarded(r *http.Request, header string) string {
	lines := r.Header.Values(header)
	if len(lines) == 0 {
		return ""
	}
	last := lines[len(lines)-1]
	return strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])
}
