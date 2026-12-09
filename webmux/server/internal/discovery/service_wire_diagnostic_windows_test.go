package discovery

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/windows"
)

func TestWindowsServiceWireDiagnostic(t *testing.T) {
	name := os.Getenv("WEBMUX_TEST_MDNS_CONTROL")
	if name == "" {
		t.Skip("requires a native connected multicast interface")
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range []string{"udp4", "udp6"} {
		for _, mode := range []string{"socket-interface", "packet-interface", "packet-source", "both-interface", "shared-port-socket", "shared-port-packet"} {
			t.Run(family+"/"+mode, func(t *testing.T) {
				probeWindowsServiceWire(t, iface, family, mode)
			})
		}
	}
}

func probeWindowsServiceWire(t *testing.T, iface *net.Interface, family, mode string) {
	t.Helper()
	listener, err := net.ListenUDP(family, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sender, err := net.ListenUDP(family, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	dst := &net.UDPAddr{IP: net.ParseIP("239.255.54.13"), Port: listener.LocalAddr().(*net.UDPAddr).Port}
	level, kind := int32(windows.IPPROTO_IP), int32(windows.IP_PKTINFO)
	zero := net.IPv4zero
	if family == "udp6" {
		dst.IP, dst.Zone = net.ParseIP("ff02::114"), iface.Name
		level, kind = windows.IPPROTO_IPV6, windows.IPV6_PKTINFO
		zero = net.IPv6zero
	}
	if strings.HasPrefix(mode, "shared-port-") {
		v4, v6, err := multicastSockets()
		if err != nil {
			t.Fatal(err)
		}
		defer closeSockets(v4, v6)
		active := v4
		if family == "udp6" {
			active = v6
		}
		if active == nil {
			t.Fatal("production shared-port socket unavailable")
		}
		sender = active
	}
	if err := windowsServicePacketInfo(listener, int(level), int(kind)); err != nil {
		t.Fatal(err)
	}
	useOption := mode == "socket-interface" || mode == "both-interface" || mode == "shared-port-socket"
	if family == "udp4" {
		if err := ipv4.NewPacketConn(listener).JoinGroup(iface, dst); err != nil {
			t.Fatal(err)
		}
		if useOption {
			if err := ipv4.NewPacketConn(sender).SetMulticastInterface(iface); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		if err := ipv6.NewPacketConn(listener).JoinGroup(iface, dst); err != nil {
			t.Fatal(err)
		}
		if useOption {
			if err := ipv6.NewPacketConn(sender).SetMulticastInterface(iface); err != nil {
				t.Fatal(err)
			}
		}
	}
	address := zero
	if mode == "packet-source" {
		addresses, err := iface.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range addresses {
			ip, _, err := net.ParseCIDR(candidate.String())
			if err == nil && ((family == "udp4" && ip.To4() != nil) || (family == "udp6" && ip.IsLinkLocalUnicast())) {
				address = ip
				break
			}
		}
		if address.IsUnspecified() {
			t.Fatal("native interface has no source address for this family")
		}
	}
	payload := []byte(fmt.Sprintf("%s/%s/%d", family, mode, time.Now().UnixNano()))
	if err := listener.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if mode == "socket-interface" || mode == "shared-port-socket" {
		_, err = sender.WriteToUDP(payload, dst)
	} else {
		var written, control int
		written, control, err = sender.WriteMsgUDP(payload, serviceSourceControl(address, iface.Index), dst)
		t.Logf("WriteMsgUDP payload=%d control=%d err=%v", written, control, err)
	}
	if err != nil {
		t.Fatalf("multicast send: %v", err)
	}
	var received, control [128]byte
	n, oobn, flags, _, err := listener.ReadMsgUDP(received[:], control[:])
	if err != nil {
		t.Fatalf("multicast recv: %v", err)
	}
	index := windowsServiceInterface(control[:oobn], level, kind)
	t.Logf("ReadMsgUDP payload=%d control=%d flags=%d index=%d expected=%d", n, oobn, flags, index, iface.Index)
	if index != iface.Index || !bytes.Equal(payload, received[:n]) {
		t.Fatal("expected payload and interface did not arrive")
	}
}
