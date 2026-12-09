package discovery

import (
	"errors"
	"net"
	"unsafe"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/windows"
)

// Go's UDPConn.WriteMsgUDP calls WSASendMsg. The Windows x/net packet
// wrappers ignore control messages, so construct Winsock packet info directly.
// See https://learn.microsoft.com/en-us/windows/win32/api/winsock2/nf-winsock2-wsasendmsg .
func serviceSourceControl(address net.IP, index int) []byte {
	headerSize := int(unsafe.Sizeof(windows.WSACMSGHDR{}))
	payloadSize := int(unsafe.Sizeof(windows.IN6_PKTINFO{}))
	if address.To4() != nil {
		payloadSize = int(unsafe.Sizeof(windows.IN_PKTINFO{}))
	}
	alignment := int(unsafe.Sizeof(uintptr(0)))
	space := (headerSize + payloadSize + alignment - 1) & ^(alignment - 1)
	control := make([]byte, space)
	header := (*windows.WSACMSGHDR)(unsafe.Pointer(&control[0]))
	header.Len = uintptr(headerSize + payloadSize)
	if ip := address.To4(); ip != nil {
		header.Level = windows.IPPROTO_IP
		header.Type = windows.IP_PKTINFO
		info := (*windows.IN_PKTINFO)(unsafe.Pointer(&control[headerSize]))
		copy(info.Addr[:], ip)
		info.Ifindex = uint32(index)
	} else {
		header.Level = windows.IPPROTO_IPV6
		header.Type = windows.IPV6_PKTINFO
		info := (*windows.IN6_PKTINFO)(unsafe.Pointer(&control[headerSize]))
		copy(info.Addr[:], address.To16())
		info.Ifindex = uint32(index)
	}
	return control
}

func windowsServicePacketInfo(conn *net.UDPConn, level, kind int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		sockErr = windows.SetsockoptInt(windows.Handle(fd), level, kind, 1)
	})
	return errors.Join(err, sockErr)
}

func prepareServiceIPv4Control(p *ipv4.PacketConn) error {
	return windowsServicePacketInfo(p.PacketConn.(*net.UDPConn), windows.IPPROTO_IP, windows.IP_PKTINFO)
}

func prepareServiceIPv6Control(p *ipv6.PacketConn) error {
	return windowsServicePacketInfo(p.PacketConn.(*net.UDPConn), windows.IPPROTO_IPV6, windows.IPV6_PKTINFO)
}

func readServiceIPv4(p *ipv4.PacketConn, payload []byte) (int, *ipv4.ControlMessage, net.Addr, error) {
	n, index, src, err := readWindowsServicePacket(p.PacketConn.(*net.UDPConn), payload, windows.IPPROTO_IP, windows.IP_PKTINFO)
	return n, &ipv4.ControlMessage{IfIndex: index}, src, err
}

func readServiceIPv6(p *ipv6.PacketConn, payload []byte) (int, *ipv6.ControlMessage, net.Addr, error) {
	n, index, src, err := readWindowsServicePacket(p.PacketConn.(*net.UDPConn), payload, windows.IPPROTO_IPV6, windows.IPV6_PKTINFO)
	return n, &ipv6.ControlMessage{IfIndex: index}, src, err
}

func readWindowsServicePacket(conn *net.UDPConn, payload []byte, level, kind int32) (int, int, *net.UDPAddr, error) {
	var control [128]byte
	n, oobn, _, src, err := conn.ReadMsgUDP(payload, control[:])
	if err != nil {
		return 0, -1, nil, err
	}
	return n, windowsServiceInterface(control[:oobn], level, kind), src, nil
}

func windowsServiceInterface(control []byte, level, kind int32) int {
	headerSize := int(unsafe.Sizeof(windows.WSACMSGHDR{}))
	alignment := int(unsafe.Sizeof(uintptr(0)))
	for len(control) >= headerSize {
		header := (*windows.WSACMSGHDR)(unsafe.Pointer(&control[0]))
		if header.Len < uintptr(headerSize) || header.Len > uintptr(len(control)) {
			break
		}
		payload := control[headerSize:header.Len]
		if header.Level == level && header.Type == kind {
			if level == windows.IPPROTO_IP && len(payload) >= int(unsafe.Sizeof(windows.IN_PKTINFO{})) {
				if index := (*windows.IN_PKTINFO)(unsafe.Pointer(&payload[0])).Ifindex; index > 0 {
					return int(index)
				}
			}
			if level == windows.IPPROTO_IPV6 && len(payload) >= int(unsafe.Sizeof(windows.IN6_PKTINFO{})) {
				if index := (*windows.IN6_PKTINFO)(unsafe.Pointer(&payload[0])).Ifindex; index > 0 {
					return int(index)
				}
			}
		}
		space := (int(header.Len) + alignment - 1) & ^(alignment - 1)
		if space >= len(control) {
			break
		}
		control = control[space:]
	}
	// The receive loops reject unknown interfaces instead of treating them as
	// wildcard observations. A link-local endpoint also needs the real zone.
	return -1
}

func writeServiceIPv4(p *ipv4.PacketConn, payload []byte, index int, dst *net.UDPAddr) {
	writeWindowsServicePacket(p.PacketConn.(*net.UDPConn), payload, index, dst)
}

func writeServiceIPv6(p *ipv6.PacketConn, payload []byte, index int, dst *net.UDPAddr) {
	writeWindowsServicePacket(p.PacketConn.(*net.UDPConn), payload, index, dst)
}

func writeWindowsServicePacket(conn *net.UDPConn, payload []byte, index int, dst *net.UDPAddr) {
	if index <= 0 {
		return
	}
	iface := net.Interface{Index: index}
	addresses, err := iface.Addrs()
	if err != nil {
		return
	}
	target := *dst
	ipv4 := target.IP.To4() != nil
	linkLocal := target.IP.IsLinkLocalUnicast() || (!ipv4 && target.IP.IsLinkLocalMulticast())
	if !ipv4 && linkLocal && target.Zone == "" {
		target.Zone = zoneName(index)
	}
	// Winsock needs an assigned source address as well as the index to
	// route multicast on the selected adapter.
	var source net.IP
	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if !ok || network.IP.IsUnspecified() || (network.IP.To4() != nil) != ipv4 {
			continue
		}
		if network.Contains(target.IP) && !target.IP.IsMulticast() {
			source = network.IP
			break
		}
		if source == nil && (ipv4 || network.IP.IsLinkLocalUnicast() == linkLocal) {
			source = network.IP
		}
	}
	if source != nil {
		_, _, _ = conn.WriteMsgUDP(payload, serviceSourceControl(source, index), &target)
	}
}
