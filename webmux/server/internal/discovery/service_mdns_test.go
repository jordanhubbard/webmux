package discovery

import (
	"context"
	"golang.org/x/net/ipv4"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pion/mdns/v2"
	"golang.org/x/net/dns/dnsmessage"
)

func mustQuery(t *testing.T, name string, typ dnsmessage.Type) []byte {
	t.Helper()
	raw, err := (&dnsmessage.Message{Questions: []dnsmessage.Question{{
		Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET,
	}}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func unpacked(t *testing.T, raw []byte) dnsmessage.Message {
	t.Helper()
	var msg dnsmessage.Message
	if err := msg.Unpack(raw); err != nil {
		t.Fatal(err)
	}
	return msg
}

func assertNoHostnameRecord(t *testing.T, msg dnsmessage.Message) {
	t.Helper()
	for _, rr := range append(append([]dnsmessage.Resource{}, msg.Answers...), msg.Additionals...) {
		if rr.Header.Type == dnsmessage.TypeA || rr.Header.Type == dnsmessage.TypeAAAA {
			t.Fatalf("published hostname address record %v for %s", rr.Header.Type, rr.Header.Name)
		}
	}
}

func TestServiceAdvertisementDoesNotClaimHostname(t *testing.T) {
	node, err := nodeService(NodeOptions{ID: strings.Repeat("ab", 16), Host: "sparky", Port: 8443, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := listenerServices("sparky", 8080, 8443, true)
	if err != nil {
		t.Fatal(err)
	}
	services := append([]mdns.ServiceInstance{node}, listeners...)
	src := &net.UDPAddr{IP: net.ParseIP("192.0.2.40"), Port: 5353}
	for _, query := range []struct {
		name string
		typ  dnsmessage.Type
	}{
		{"sparky.local.", dnsmessage.TypeA},
		{"sparky.local.", dnsmessage.TypeAAAA},
		{"sparky.local.", dnsmessage.TypeALL},
	} {
		raw, dst, ok := responseToQuery(services, mustQuery(t, query.name, query.typ), src)
		if ok || raw != nil || dst != nil {
			t.Fatalf("answered %s %v for the system hostname", query.name, query.typ)
		}
	}

	combined, err := (&dnsmessage.Message{Questions: []dnsmessage.Question{
		{Name: dnsmessage.MustNewName("_webmux._tcp.local."), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET},
		{Name: dnsmessage.MustNewName("sparky.local."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
	}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	raw, _, ok := responseToQuery(services, combined, src)
	if !ok {
		t.Fatal("service query produced no advertisement")
	}
	msg := unpacked(t, raw)
	assertNoHostnameRecord(t, msg)

	for _, service := range []string{"_webmux-node._tcp.local.", "_webmux._tcp.local.", "_webmuxs._tcp.local."} {
		raw, _, ok = responseToQuery(services, mustQuery(t, service, dnsmessage.TypePTR), src)
		if !ok {
			t.Fatalf("no PTR response for %s", service)
		}
		msg = unpacked(t, raw)
		assertNoHostnameRecord(t, msg)
		var srv *dnsmessage.SRVResource
		for _, rr := range append(msg.Answers, msg.Additionals...) {
			if rr.Header.Type == dnsmessage.TypeSRV {
				body, _ := rr.Body.(*dnsmessage.SRVResource)
				srv = body
			}
		}
		if srv == nil || srv.Target.String() != "sparky.local." {
			t.Fatalf("%s SRV target = %+v, want sparky.local.", service, srv)
		}
	}

	instance := node.Instance + "." + NodeService + ".local."
	raw, _, ok = responseToQuery(services, mustQuery(t, instance, dnsmessage.TypeALL), src)
	if !ok {
		t.Fatal("instance query produced no service records")
	}
	msg = unpacked(t, raw)
	assertNoHostnameRecord(t, msg)
	sawSRV, sawTXT := false, false
	for _, rr := range msg.Answers {
		switch rr.Header.Type {
		case dnsmessage.TypeSRV:
			sawSRV = true
		case dnsmessage.TypeTXT:
			sawTXT = true
		}
	}
	if !sawSRV || !sawTXT {
		t.Fatalf("instance response missing SRV or TXT: %+v", msg.Answers)
	}

	asm := &serviceAssembler{browse: []string{NodeService, clearService, secureService}}
	events := asm.ingest(append(append([]dnsmessage.Resource{}, msg.Answers...), msg.Additionals...), netip.MustParseAddr("192.0.2.40"))
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Addr.String() != "192.0.2.40" || events[0].Instance.Port != 8443 {
		t.Fatalf("event = %+v", events[0])
	}
	if !strings.EqualFold(strings.TrimSuffix(events[0].Instance.Host, "."), "sparky.local") {
		t.Fatalf("host = %s", events[0].Instance.Host)
	}
	if len(events[0].Instance.Text) != 3 {
		t.Fatalf("txt = %+v", events[0].Instance.Text)
	}
}

func TestBoundServiceWriterUsesAssignedInterfaceAndCloses(t *testing.T) {
	address := net.IPv4(127, 0, 0, 1)
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback net.Interface
	for _, candidate := range interfaces {
		addresses, err := candidate.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, assigned := range addresses {
			ip, _, err := net.ParseCIDR(assigned.String())
			if err == nil && ip.Equal(address) {
				loopback = candidate
			}
		}
	}
	if loopback.Index == 0 {
		t.Fatal("IPv4 loopback interface not found")
	}
	receiver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: address})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	write, err := boundServiceWriter(sender, netip.MustParseAddr(address.String()), []net.Interface{loopback})
	if err != nil {
		t.Fatal(err)
	}
	node, err := nodeService(NodeOptions{ID: strings.Repeat("ab", 16), Host: "bound-fixture", Port: 8443, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	destination := receiver.LocalAddr().(*net.UDPAddr)
	raw, _, ok := responseToQuery([]mdns.ServiceInstance{node}, mustQuery(t, NodeService+".local.", dnsmessage.TypePTR), destination)
	if !ok {
		t.Fatal("service reply not generated")
	}
	write(raw, loopback.Index+1, destination)
	if err := receiver.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 9000)
	if _, _, err := receiver.ReadFromUDP(buf); err == nil {
		t.Fatal("advertised outside the listener interface")
	} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatal(err)
	}
	write(raw, loopback.Index, destination)
	if err := receiver.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	n, source, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	if !source.IP.Equal(address) || source.Port != sender.LocalAddr().(*net.UDPAddr).Port {
		t.Fatalf("service reply source %v differs from bound sender %v", source, sender.LocalAddr())
	}
	assertNoHostnameRecord(t, unpacked(t, buf[:n]))
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.WriteToUDP(raw, destination); err == nil {
		t.Fatal("bound advertisement sender survived close")
	}
}

func TestBoundServiceWriterRefusesAddressOutsideInterfaceScope(t *testing.T) {
	write, err := boundServiceWriter(nil, netip.MustParseAddr("127.0.0.1"), nil)
	if err == nil || write != nil {
		t.Fatal("listener address outside selected interfaces acquired an advertisement sender")
	}
}

func TestBoundServiceAcceptsUnicastQuestions(t *testing.T) {
	address := net.IPv4(127, 0, 0, 1)
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback net.Interface
	for _, ifi := range interfaces {
		addresses, err := ifi.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range addresses {
			ip, _, err := net.ParseCIDR(candidate.String())
			if err == nil && ip.Equal(address) {
				loopback = ifi
			}
		}
	}
	if loopback.Index == 0 {
		t.Fatal("IPv4 loopback interface not found")
	}
	service, err := nodeService(NodeOptions{ID: strings.Repeat("cd", 16), Host: "unicast-fixture", Port: 8443, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	// Own the socket and port: macOS delegates real publication to Bonjour,
	// which can answer or consume questions sent to its shared port 5353.
	server, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	packets := ipv4.NewPacketConn(server)
	if err := prepareServiceIPv4Control(packets); err != nil {
		t.Fatal(err)
	}
	if err := packets.SetTTL(255); err != nil {
		t.Fatal(err)
	}
	write, err := boundServiceWriter(server, netip.MustParseAddr(address.String()), []net.Interface{loopback})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	failed := make(chan error, 1)
	go func() {
		defer close(done)
		readIPv4(ctx, packets, map[int]bool{loopback.Index: true}, []mdns.ServiceInstance{service}, nil, nil, func(err error) { failed <- err }, write)
	}()
	t.Cleanup(func() {
		cancel()
		_ = server.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("owned discovery reader survived close")
		}
		select {
		case err := <-failed:
			t.Error("owned discovery reader failed", err)
		default:
		}
	})
	query, err := net.ListenUDP("udp4", &net.UDPAddr{IP: address})
	if err != nil {
		t.Fatal(err)
	}
	defer query.Close()
	if err := ipv4.NewPacketConn(query).SetTTL(255); err != nil {
		t.Fatal(err)
	}
	port := server.LocalAddr().(*net.UDPAddr).Port
	if _, err := query.WriteToUDP(mustQuery(t, NodeService+".local.", dnsmessage.TypePTR), &net.UDPAddr{IP: address, Port: port}); err != nil {
		t.Fatal(err)
	}
	if err := query.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 9000)
	n, source, err := query.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("source-controlled service did not answer a direct unicast question: %v", err)
	}
	if !source.IP.Equal(address) || source.Port != port {
		t.Fatalf("unicast reply came from %v", source)
	}
	msg := unpacked(t, buf[:n])
	if !msg.Header.Response || len(msg.Answers) == 0 {
		t.Fatal("unicast service reply is empty")
	}
	instance, _, _ := advertisedNames(service)
	owned := false
	for _, rr := range msg.Answers {
		if ptr, ok := rr.Body.(*dnsmessage.PTRResource); ok && strings.EqualFold(ptr.PTR.String(), instance) {
			owned = true
		}
	}
	if !owned {
		t.Fatal("unicast reply did not describe the owned service instance")
	}
	assertNoHostnameRecord(t, msg)
}

func TestServiceSourceControlIPv6Wire(t *testing.T) {
	address := net.IPv6loopback
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback net.Interface
	for _, ifi := range interfaces {
		addresses, err := ifi.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range addresses {
			ip, _, err := net.ParseCIDR(candidate.String())
			if err == nil && ip.Equal(address) {
				loopback = ifi
			}
		}
	}
	if loopback.Index == 0 {
		t.Fatal("IPv6 loopback interface not found")
	}
	receiver, err := net.ListenUDP("udp6", &net.UDPAddr{IP: address})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, err := net.ListenUDP("udp6", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	binding := netip.MustParseAddr(address.String())
	if _, err := boundServiceWriter(sender, binding.WithZone(loopback.Name+"-wrong"), []net.Interface{loopback}); err == nil {
		t.Fatal("advertised a listener on an interface outside its scope")
	}
	write, err := boundServiceWriter(sender, binding.WithZone(loopback.Name), []net.Interface{loopback})
	if err != nil {
		t.Fatal(err)
	}
	service, err := nodeService(NodeOptions{ID: strings.Repeat("ef", 16), Host: "ipv6-wire-fixture", Port: 8443, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	destination := receiver.LocalAddr().(*net.UDPAddr)
	raw, _, ok := responseToQuery([]mdns.ServiceInstance{service}, mustQuery(t, NodeService+".local.", dnsmessage.TypePTR), destination)
	if !ok {
		t.Fatal("service reply not generated")
	}
	write(raw, loopback.Index, destination)
	if err := receiver.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 9000)
	n, source, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("explicit IPv6 source control did not send a service reply: %v", err)
	}
	if !source.IP.Equal(address) || source.Port != sender.LocalAddr().(*net.UDPAddr).Port {
		t.Fatalf("IPv6 service reply source %v differs from sender %v", source, sender.LocalAddr())
	}
	msg := unpacked(t, buf[:n])
	if !msg.Header.Response || len(msg.Answers) == 0 {
		t.Fatal("IPv6 service reply is empty")
	}
	assertNoHostnameRecord(t, msg)
}
