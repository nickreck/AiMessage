package remote

import (
	"net"
	"os"
	"strings"
)

// Addresses are the names and IP addresses a phone can reach this Mac at.
type Addresses struct {
	// Names are the host name and its .local (Bonjour) name.
	Names []string
	// IPs are the addresses of the network interfaces that are up, without loopback and
	// link-local ones (a Tailscale 100.x address is included).
	IPs []net.IP
}

// Hosts is what a phone tries, in order: the .local name, then every IP address.
func (a Addresses) Hosts() []string {
	var out []string
	for _, n := range a.Names {
		if strings.HasSuffix(n, ".local") {
			out = append(out, n)
		}
	}
	for _, ip := range a.IPs {
		out = append(out, ip.String())
	}
	return out
}

// LocalAddresses reads the host name and the interface addresses.
func LocalAddresses() Addresses {
	var a Addresses
	if h, err := os.Hostname(); err == nil && h != "" {
		base := strings.TrimSuffix(strings.ToLower(h), ".local")
		a.Names = []string{base, base + ".local"}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		if ip := ipnet.IP; usable(ip) {
			a.IPs = append(a.IPs, ip)
		}
	}
	return a
}

// usable reports whether a phone could reach ip: not loopback, link-local or unspecified.
func usable(ip net.IP) bool {
	return !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() && !ip.IsMulticast()
}
