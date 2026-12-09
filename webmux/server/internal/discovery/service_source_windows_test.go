package discovery

import (
	"net"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsServicePacketInterface(t *testing.T) {
	for _, test := range []struct {
		name        string
		address     net.IP
		level, kind int32
	}{
		{"IPv4", net.IPv4zero, windows.IPPROTO_IP, windows.IP_PKTINFO},
		{"IPv6", net.IPv6zero, windows.IPPROTO_IPV6, windows.IPV6_PKTINFO},
	} {
		t.Run(test.name, func(t *testing.T) {
			packetInfo := serviceSourceControl(test.address, 14)
			if got := windowsServiceInterface(packetInfo, test.level, test.kind); got != 14 {
				t.Fatalf("interface = %d, want 14", got)
			}
			for _, invalid := range [][]byte{nil, packetInfo[:len(packetInfo)/2], serviceSourceControl(test.address, 0)} {
				if got := windowsServiceInterface(invalid, test.level, test.kind); got >= 0 {
					t.Fatalf("invalid control message yielded interface %d", got)
				}
			}
		})
	}
}
