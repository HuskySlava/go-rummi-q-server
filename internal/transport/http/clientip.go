package transport

import (
	"net/http"
	"net/netip"
	"strings"
)

// What can be wrong with the address of a client. Mostly it means that the proxy
// or RQ_TRUST_PROXY is not set up right, and then many players may share one
// address and its limits.
const (
	addressIgnored   = "X-Forwarded-For is ignored, because RQ_TRUST_PROXY is not set"
	addressMissing   = "X-Forwarded-For is missing"
	addressInvalid   = "X-Forwarded-For does not end with an address"
	addressNotAlone  = "X-Forwarded-For has more than one entry"
	addressNotPublic = "X-Forwarded-For has an address that is not public"
)

// clientKey names the client for the limits.
func clientKey(r *http.Request, trustProxy bool) string {
	addr, _ := clientIP(r, trustProxy)
	return addressKey(addr)
}

// addressKey returns the key of an address. For IPv6 that is the /64 network,
// because one client usually has all of its addresses.
func addressKey(addr netip.Addr) string {
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// clientIP returns the address of the connection. If that belongs to a trusted
// proxy, it returns the address that the proxy has seen: the last entry, because
// the client itself can send all entries before it. The proxy should send only
// one. The problem says what is wrong, and is empty if nothing is.
func clientIP(r *http.Request, trustProxy bool) (addr netip.Addr, problem string) {
	// If this fails, all such clients share the zero address and its limits.
	addrPort, _ := netip.ParseAddrPort(r.RemoteAddr)
	connection := addrPort.Addr().Unmap().WithZone("")

	lines := r.Header.Values("X-Forwarded-For")
	switch {
	case !trustProxy && len(lines) > 0:
		return connection, addressIgnored
	case !trustProxy:
		return connection, ""
	case len(lines) == 0:
		return connection, addressMissing
	}

	addr, err := netip.ParseAddr(lastForwarded(r, "X-Forwarded-For"))
	if err != nil {
		return connection, addressInvalid
	}
	addr = addr.Unmap().WithZone("")
	switch {
	case len(lines) > 1 || strings.Contains(lines[0], ","):
		return addr, addressNotAlone
	case addr.IsPrivate() || !addr.IsGlobalUnicast():
		return addr, addressNotPublic
	}
	return addr, ""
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
