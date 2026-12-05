//go:build !windows

package discovery

import (
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"net"
)

func serviceSourceControl(address net.IP, index int) []byte {
	if address.To4() != nil {
		return (&ipv4.ControlMessage{Src: address, IfIndex: index}).Marshal()
	}
	return (&ipv6.ControlMessage{Src: address, IfIndex: index}).Marshal()
}
