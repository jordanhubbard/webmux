package discovery

import (
	"net/netip"
	"slices"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestNodeIPv6AnswersRequireRequestedHostAndOnLinkAddress(t *testing.T) {
	name := dnsmessage.MustNewName("peer.local.")
	other := dnsmessage.MustNewName("unrelated.local.")
	prefixes := []netip.Prefix{netip.MustParsePrefix("fd12:3456::/64")}
	record := func(name dnsmessage.Name, ip string, ttl uint32) dnsmessage.Resource {
		return dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: ttl},
			Body:   &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr(ip).As16()},
		}
	}
	reply := dnsmessage.Message{
		Header: dnsmessage.Header{ID: 5, Response: true},
		Answers: []dnsmessage.Resource{
			record(name, "fd12:3456::12", 60),
			record(other, "fd12:3456::24", 60),
			record(name, "2001:db8::1", 60),
			record(name, "fe80::42", 60),
			record(name, "fd12:3456::90", 0),
		},
		Additionals: []dnsmessage.Resource{record(name, "fd12:3456::fe", 60)},
	}
	want := []netip.Addr{netip.MustParseAddr("fd12:3456::12")}
	if got := nodeIPv6Answers(reply, 5, name, prefixes); !slices.Equal(got, want) {
		t.Fatalf("received %v, want %v", got, want)
	}
	if got := nodeIPv6Answers(reply, 4, name, prefixes); len(got) != 0 {
		t.Fatalf("received addresses for another query: %v", got)
	}
	reply.Truncated = true
	if got := nodeIPv6Answers(reply, 5, name, prefixes); len(got) != 0 {
		t.Fatalf("received addresses from a truncated reply: %v", got)
	}
}
