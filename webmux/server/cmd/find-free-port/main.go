// Source Make uses the same native listener semantics as the server (#839).
package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
)

type probeAddress struct {
	network string
	host    string
}

// Check specific addresses as well as wildcards. BSD allows a wildcard and a
// specific listener to coexist, so checking only a wildcard can miss an owner.
func localProbeAddresses() ([]probeAddress, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	seen := make(map[probeAddress]bool)
	var result []probeAddress
	add := func(network, host string) {
		p := probeAddress{network, host}
		if !seen[p] {
			seen[p] = true
			result = append(result, p)
		}
	}
	v4, v6 := false, false
	for _, iface := range interfaces {
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, address := range addresses {
			var ip net.IP
			switch address := address.(type) {
			case *net.IPNet:
				ip = address.IP
			case *net.IPAddr:
				ip = address.IP
			}
			if ip == nil || ip.IsUnspecified() {
				continue
			}
			if ip.To4() != nil {
				v4 = true
				add("tcp4", ip.String())
			} else {
				v6 = true
				host := ip.String()
				if ip.IsLinkLocalUnicast() {
					host += "%" + iface.Name
				}
				add("tcp6", host)
			}
		}
	}
	// Probe broad listeners first. On BSD, opening a more specific probe
	// beside an existing wildcard owner can intercept that owner's traffic.
	// The default dual-stack listener precedes family-specific wildcards,
	// which precede individual interface addresses.
	specific := result
	result = nil
	add("tcp", "")
	if v4 {
		add("tcp4", "0.0.0.0")
	}
	if v6 {
		add("tcp6", "::")
	}
	result = append(result, specific...)
	return result, nil
}

func portAvailable(port int, probes []probeAddress) bool {
	return probePort(port, probes, net.Listen)
}

func probePort(port int, probes []probeAddress, listen func(string, string) (net.Listener, error)) bool {
	for _, probe := range probes {
		listener, err := listen(probe.network, net.JoinHostPort(probe.host, strconv.Itoa(port)))
		if err != nil {
			return false
		}
		if err := listener.Close(); err != nil {
			return false
		}
	}
	return true
}

func findFreePort(preferred, searchRange int) (int, error) {
	if preferred < 1 || preferred > 65535 || searchRange < 1 {
		return 0, fmt.Errorf("invalid preferred port or search range")
	}
	probes, err := localProbeAddresses()
	if err != nil {
		return 0, fmt.Errorf("cannot inspect local listener addresses: %w", err)
	}
	for port := preferred; port <= 65535 && port-preferred < searchRange; port++ {
		if portAvailable(port, probes) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free port found starting at %d", preferred)
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: find-free-port <preferred-port>")
	}
	preferred, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("preferred port must be an integer from 1 to 65535")
	}
	port, err := findFreePort(preferred, 20)
	if err != nil {
		return err
	}
	if port != preferred {
		fmt.Fprintf(stderr, "warning: port %d is in use; using %d instead\n", preferred, port)
	}
	fmt.Fprintln(stdout, port)
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
