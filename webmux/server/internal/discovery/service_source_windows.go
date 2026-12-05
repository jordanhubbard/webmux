package discovery

import (
	"golang.org/x/sys/windows"
	"net"
	"unsafe"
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
