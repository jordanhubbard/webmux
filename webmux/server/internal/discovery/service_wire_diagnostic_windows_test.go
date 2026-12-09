package discovery

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pion/mdns/v2"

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
		for _, mode := range []string{"socket-interface", "service-writer"} {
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
	v4, v6, err := multicastSockets()
	if err != nil {
		t.Fatal(err)
	}
	defer closeSockets(v4, v6)
	sender := v4
	if family == "udp6" {
		sender = v6
	}
	if sender == nil {
		t.Fatal("production shared-port socket unavailable")
	}
	dst := &net.UDPAddr{IP: net.ParseIP("239.255.54.13"), Port: listener.LocalAddr().(*net.UDPAddr).Port}
	level, kind := int32(windows.IPPROTO_IP), int32(windows.IP_PKTINFO)
	if family == "udp6" {
		dst.IP, dst.Zone = net.ParseIP("ff02::114"), iface.Name
		level, kind = windows.IPPROTO_IPV6, windows.IPV6_PKTINFO
	}
	if err := windowsServicePacketInfo(listener, int(level), int(kind)); err != nil {
		t.Fatal(err)
	}
	useOption := mode == "socket-interface"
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
	payload := []byte(fmt.Sprintf("%s/%s/%d", family, mode, time.Now().UnixNano()))
	if err := listener.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if useOption {
		if _, err := sender.WriteToUDP(payload, dst); err != nil {
			t.Fatalf("multicast send: %v", err)
		}
	} else if family == "udp4" {
		writeServiceIPv4(ipv4.NewPacketConn(sender), payload, iface.Index, dst)
	} else {
		writeServiceIPv6(ipv6.NewPacketConn(sender), payload, iface.Index, dst)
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

func TestWindowsMulticastInterfaceIsolation(t *testing.T) {
	name := os.Getenv("WEBMUX_TEST_MDNS_CONTROL")
	if name == "" {
		t.Skip("requires native multicast interfaces")
	}
	primary, err := net.InterfaceByName(name)
	if err != nil {
		t.Fatal(err)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sender, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	in, out := ipv4.NewPacketConn(listener), ipv4.NewPacketConn(sender)
	if err := prepareServiceIPv4Control(in); err != nil {
		t.Fatal(err)
	}
	group := &net.UDPAddr{IP: net.ParseIP("239.255.54.14"), Port: listener.LocalAddr().(*net.UDPAddr).Port}
	service, err := nodeService(NodeOptions{ID: strings.Repeat("b", 32), Host: "webmux-scope-diagnostic", Port: 19311, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := ptrQuery(service.Service + ".local.")
	if err != nil {
		t.Fatal(err)
	}
	if err := in.JoinGroup(primary, group); err != nil {
		t.Fatal(err)
	}
	observe := func(index int) bool {
		t.Helper()
		if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		writeServiceIPv4(out, wire, index, group)
		var received [512]byte
		n, actual, _, err := readWindowsServicePacket(listener, received[:], windows.IPPROTO_IP, windows.IP_PKTINFO)
		t.Logf("wire control sent on %d, received on %d, error: %v", index, actual, err)
		return err == nil && actual == index && bytes.Equal(wire, received[:n])
	}
	if !observe(primary.Index) {
		t.Fatal("primary interface did not pass the raw receive control")
	}
	var second *net.Interface
	for _, candidate := range interfaces {
		if candidate.Index == primary.Index || candidate.Flags&(net.FlagUp|net.FlagMulticast) != net.FlagUp|net.FlagMulticast {
			continue
		}
		if err := in.JoinGroup(&candidate, group); err == nil && observe(candidate.Index) {
			second = &candidate
			break
		}
	}
	if second == nil {
		t.Skip("runner has no second interface with working native multicast loopback")
	}
	for _, scope := range [][2]int{{primary.Index, second.Index}, {second.Index, primary.Index}} {
		t.Run(fmt.Sprintf("allow-%d-refuse-%d", scope[0], scope[1]), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dispatched := make(chan int, 8)
			done := make(chan struct{})
			go func() {
				defer close(done)
				readIPv4(ctx, in, map[int]bool{scope[0]: true}, []mdns.ServiceInstance{service}, nil, nil, nil, func(_ []byte, index int, _ *net.UDPAddr) {
					dispatched <- index
				})
			}()
			defer func() { cancel(); <-done }()
			writeServiceIPv4(out, wire, scope[1], group)
			writeServiceIPv4(out, wire, scope[0], group)
			select {
			case index := <-dispatched:
				if index != scope[0] {
					t.Fatalf("out-of-scope interface %d dispatched", index)
				}
			case <-time.After(time.Second):
				t.Fatal("in-scope query was not dispatched")
			}
			select {
			case index := <-dispatched:
				t.Fatalf("unexpected extra dispatch on interface %d", index)
			case <-time.After(250 * time.Millisecond):
			}
		})
	}
}
