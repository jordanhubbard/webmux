package discovery

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pion/mdns/v2"
)

func TestMacBrowseDoesNotClaimHostname(t *testing.T) {
	source, err := os.ReadFile("mac.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, forbidden := range []string{"WithLocalNames", "WithService", "rocky", "natasha", "bullwinkle", "puck", "sparky", "madmax"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("mac discovery must query service records only, found %q", forbidden)
		}
	}
	if MacService != "_mac._tcp" {
		t.Fatalf("service type %s", MacService)
	}
}

func TestAcceptMacServiceIgnoresPersonalityText(t *testing.T) {
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	event := mdns.ServiceEvent{
		Addr: netip.MustParseAddr("192.0.2.10"),
		Instance: mdns.ServiceInstance{
			Instance: "mac-puck",
			Service:  MacService,
			Domain:   "local.",
			Host:     "puck.local.",
			Port:     8741,
			Text: []mdns.TXTEntry{
				{Key: "v", Value: []byte("1")},
				{Key: "personality", Value: []byte("rocky")},
			},
		},
	}
	candidate, ok := acceptMacService(event, now)
	if !ok {
		t.Fatal("expected a service record")
	}
	if candidate.Host != "puck.local" || candidate.Port != 8741 || candidate.TLS {
		t.Fatalf("candidate %+v", candidate)
	}
	encoded := candidate.Instance + candidate.Host + candidate.Address
	if strings.Contains(encoded, "rocky") {
		t.Fatal("personality text was stored on the service record")
	}
	event.Instance.Text = append(event.Instance.Text, mdns.TXTEntry{Key: "tls", Value: []byte("maybe")})
	if _, ok := acceptMacService(event, now); ok {
		t.Fatal("invalid tls text was accepted")
	}
}
