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

func prepareServiceIPv4Control(p *ipv4.PacketConn) error {
	_ = p.SetControlMessage(ipv4.FlagInterface|ipv4.FlagTTL, true)
	return nil
}

func prepareServiceIPv6Control(p *ipv6.PacketConn) error {
	_ = p.SetControlMessage(ipv6.FlagInterface|ipv6.FlagHopLimit, true)
	return nil
}

func readServiceIPv4(p *ipv4.PacketConn, payload []byte) (int, *ipv4.ControlMessage, net.Addr, error) {
	return p.ReadFrom(payload)
}

func readServiceIPv6(p *ipv6.PacketConn, payload []byte) (int, *ipv6.ControlMessage, net.Addr, error) {
	return p.ReadFrom(payload)
}

func writeServiceIPv4(p *ipv4.PacketConn, payload []byte, index int, dst *net.UDPAddr) {
	_, _ = p.WriteTo(payload, &ipv4.ControlMessage{IfIndex: index}, dst)
}

func writeServiceIPv6(p *ipv6.PacketConn, payload []byte, index int, dst *net.UDPAddr) {
	_, _ = p.WriteTo(payload, &ipv6.ControlMessage{IfIndex: index}, dst)
}
