package discovery

import (
	"net"
	"net/netip"
	"strings"
	"testing"

	"github.com/pion/mdns/v2"
	"golang.org/x/net/dns/dnsmessage"
)

func TestNodeServiceAddressRecordsDoNotReplaceBoundSource(t *testing.T) {
	node, err := nodeService(NodeOptions{ID: strings.Repeat("ab", 16), Host: "bound-source", Port: 8443, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	source := netip.MustParseAddr("192.0.2.40")
	assembler := &serviceAssembler{browse: []string{NodeService}}
	serviceRecords := func(port uint16) []dnsmessage.Resource {
		t.Helper()
		node.Port = port
		raw, _, ok := responseToQuery([]mdns.ServiceInstance{node}, mustQuery(t, NodeService+".local.", dnsmessage.TypePTR), &net.UDPAddr{IP: net.IP(source.AsSlice()), Port: mdnsPort})
		if !ok {
			t.Fatal("service reply missing")
		}
		msg := unpacked(t, raw)
		return append(msg.Answers, msg.Additionals...)
	}
	initial := assembler.ingest(serviceRecords(8443), source)
	if len(initial) != 1 || initial[0].Addr != source {
		t.Fatal("initial bound endpoint missing")
	}
	// The hostname responder owns all of the host's addresses, including ones
	// on which this particular WebMux listener is not bound. Its traffic must
	// neither replace a node endpoint nor refresh a departed node's lifetime.
	hostRecords := []dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("bound-source.local."), Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 120},
		Body:   &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("fd00::99").As16()},
	}}
	if events := assembler.ingest(hostRecords, netip.MustParseAddr("fd00::99")); len(events) != 0 {
		t.Fatal("hostname-only record changed or refreshed a node endpoint")
	}
	for _, combined := range []bool{false, true} {
		records := serviceRecords(9443)
		if combined {
			records = append(records, hostRecords...)
		}
		events := assembler.ingest(records, source)
		if len(events) != 1 || events[0].Addr != source || events[0].Instance.Port != 9443 {
			t.Fatal("replacement service port was paired with an unrelated hostname address")
		}
	}
}

func TestOtherServiceStillUsesHostnameAddressRecords(t *testing.T) {
	service := mdns.ServiceInstance{Instance: "generic", Service: clearService, Host: "generic.local.", Port: 8080}
	raw, _, ok := responseToQuery([]mdns.ServiceInstance{service}, mustQuery(t, clearService+".local.", dnsmessage.TypePTR), nil)
	if !ok {
		t.Fatal("generic service reply missing")
	}
	msg := unpacked(t, raw)
	assembler := &serviceAssembler{browse: []string{clearService}}
	assembler.ingest(append(msg.Answers, msg.Additionals...), netip.MustParseAddr("192.0.2.10"))
	address := netip.MustParseAddr("192.0.2.20")
	events := assembler.ingest([]dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("generic.local."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 120},
		Body:   &dnsmessage.AResource{A: address.As4()},
	}}, netip.MustParseAddr("192.0.2.10"))
	if len(events) != 1 || events[0].Addr != address {
		t.Fatal("generic DNS-SD hostname resolution changed")
	}
}
