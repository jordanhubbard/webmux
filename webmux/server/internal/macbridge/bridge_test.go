package macbridge

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

func TestSelectLocalCoalescesAddressesOfOneService(t *testing.T) {
	addresses := []string{"127.0.0.1", "::1", "fd00::20", "192.0.2.20", "203.0.113.20"}
	locals := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1"), netip.MustParseAddr("fd00::20"), netip.MustParseAddr("192.0.2.20")}
	for reverse := 0; reverse < 2; reverse++ {
		var candidates []discovery.MacCandidate
		for i := range addresses {
			if reverse == 1 {
				i = len(addresses) - i - 1
			}
			candidates = append(candidates, discovery.MacCandidate{Instance: "mac-this-node", Host: "this-node.local.", Address: addresses[i], Port: 8789})
		}
		selected, ok := SelectLocal(candidates, "this-node", locals)
		if !ok || selected.Address != "192.0.2.20" {
			t.Fatalf("multi-address service: selected %+v, ok %v", selected, ok)
		}
	}
	selected, ok := SelectLocal([]discovery.MacCandidate{{Instance: "mac", Host: "other-label.local", Address: "fe80::20%eth0", Port: 8789}}, "this-node", []netip.Addr{netip.MustParseAddr("fe80::20")})
	if !ok || selected.Address != "fe80::20%eth0" {
		t.Fatalf("scoped local IPv6 address was lost: %+v, %v", selected, ok)
	}
}

func TestSelectLocalRefusesDistinctOrConflictingServices(t *testing.T) {
	base := discovery.MacCandidate{Instance: "mac", Host: "this-node.local", Address: "192.0.2.20", Port: 8789}
	for _, change := range []string{"instance", "port", "tls"} {
		t.Run(change, func(t *testing.T) {
			other := base
			switch change {
			case "instance":
				other.Instance = "another-service"
			case "port":
				other.Port++
			case "tls":
				other.TLS = true
			}
			if selected, ok := SelectLocal([]discovery.MacCandidate{base, other}, "this-node", []netip.Addr{netip.MustParseAddr(base.Address)}); ok {
				t.Fatalf("ambiguous service accepted: %+v", selected)
			}
		})
	}
}

func TestEvaluateDistinguishesReaderAuthorizationFromDiscovery(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		host, rawPort, _ := net.SplitHostPort(server.Listener.Addr().String())
		port, _ := strconv.Atoi(rawPort)
		status := Evaluate(context.Background(), []discovery.MacCandidate{{Instance: "mac", Host: "this-node.local", Address: host, Port: uint16(port)}}, "this-node", []netip.Addr{netip.MustParseAddr(host)}, server.Client())
		server.Close()
		if !status.Discovered || status.Enabled || status.Detail != "mac discovered; a scoped reader connection is required" {
			t.Fatalf("HTTP %d was misreported: %+v", code, status)
		}
	}
}

func TestProductionBridgeDoesNotHardcodeFleetNames(t *testing.T) {
	source, err := os.ReadFile("bridge.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"rocky", "natasha", "bullwinkle", "puck", "sparky", "madmax"} {
		if strings.Contains(strings.ToLower(string(source)), word) {
			t.Fatalf("bridge hardcodes %s", word)
		}
	}
}

func TestAbsentBridgeDoesNotDial(t *testing.T) {
	status := Evaluate(context.Background(), nil, "puck", nil, nil)
	if status.Discovered || status.Enabled || len(status.Personalities) != 0 || status.Contract != Contract {
		t.Fatalf("status %+v", status)
	}
}

func TestEvaluateNeverReadsPeerMACAsLocal(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`[{"id":"foreign","name":"peer-personality","status":"active"}]`))
	}))
	defer server.Close()
	host, rawPort, _ := net.SplitHostPort(server.Listener.Addr().String())
	port, _ := strconv.Atoi(rawPort)
	for _, example := range []struct {
		name, host string
		locals     []netip.Addr
	}{
		{"peer-only", "peer.local", []netip.Addr{netip.MustParseAddr("192.0.2.20")}},
		{"matching-name-with-foreign-address", "this-node.local", []netip.Addr{netip.MustParseAddr("192.0.2.20")}},
		{"peer-advertised-loopback", "peer.local", []netip.Addr{netip.MustParseAddr(host)}},
	} {
		t.Run(example.name, func(t *testing.T) {
			status := Evaluate(context.Background(), []discovery.MacCandidate{{Instance: "mac", Host: example.host, Address: host, Port: uint16(port)}}, "this-node", example.locals, server.Client())
			if status.Discovered || status.Enabled || status.Connection != "local_service_missing" || status.Detail != "No MAC service was discovered on this host" || requests.Load() != 0 {
				t.Fatalf("foreign service read or missing local service misreported: %+v requests=%d", status, requests.Load())
			}
		})
	}
}

func TestEvaluateSeparatesMissingAndConflictingLocalServices(t *testing.T) {
	local := []netip.Addr{netip.MustParseAddr("192.0.2.20")}
	missing := Evaluate(context.Background(), nil, "this-node", local, nil)
	if missing.Connection != "local_service_missing" || missing.Enabled {
		t.Fatalf("missing local service: %+v", missing)
	}
	conflict := Evaluate(context.Background(), []discovery.MacCandidate{
		{Instance: "mac-one", Host: "this-node.local", Address: "192.0.2.20", Port: 8789},
		{Instance: "mac-two", Host: "this-node.local", Address: "192.0.2.20", Port: 8790},
	}, "this-node", local, nil)
	if conflict.Connection != "local_service_ambiguous" || conflict.Enabled || conflict.Detail != "Conflicting MAC services were discovered on this host" {
		t.Fatalf("conflicting local services: %+v", conflict)
	}
}

func TestPersonalityComesFromTheReport(t *testing.T) {
	// Expected fleet result when each host's mac reports that personality.
	// A different report must pass through unchanged; nothing maps the host.
	expected := []struct{ host, reported string }{
		{"puck", "rocky"},
		{"sparky", "natasha"},
		{"madmax", "bullwinkle"},
		{"puck", "not-rocky"},
	}
	for _, item := range expected {
		t.Run(item.host+"/"+item.reported, func(t *testing.T) {
			var seen string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = r.URL.Path
				if strings.Contains(r.URL.RawQuery, "hostname") {
					t.Fatal("personality read used the hostname as a key")
				}
				_, _ = w.Write([]byte(`[{"id":"h1","name":"` + item.reported + `","status":"active","hostname":"` + item.host + `"}]`))
			}))
			defer server.Close()
			body := server.Client()
			personalities, err := ReadPersonalities(context.Background(), server.URL, body)
			if err != nil {
				t.Fatal(err)
			}
			if seen != "/persona-instances" || len(personalities) != 1 || personalities[0].Name != item.reported {
				t.Fatalf("path %s personalities %+v", seen, personalities)
			}
			candidate := discovery.MacCandidate{Instance: "mac", Host: item.host + ".local", Address: "192.0.2.20", Port: 9}
			selected, ok := SelectLocal([]discovery.MacCandidate{
				candidate,
				{Instance: "other", Host: "elsewhere.local", Address: "192.0.2.21", Port: 9},
			}, item.host, []netip.Addr{netip.MustParseAddr(candidate.Address)})
			if !ok || selected.Host != item.host+".local" {
				t.Fatalf("selected %+v ok %v", selected, ok)
			}
		})
	}
}

func TestEvaluateEnablesOnlyTheMatchingNode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"hermes-1","name":"natasha","status":"active"},{"id":"old","name":"retired-name","status":"retired"}]`))
	}))
	defer server.Close()
	host, rawPort, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := netip.ParseAddr(host)
	if err != nil {
		t.Fatal(err)
	}
	candidates := []discovery.MacCandidate{{
		Instance: "mac-here", Host: "this-node.local", Address: parsed.String(), Port: uint16(number),
	}}
	status := Evaluate(context.Background(), candidates, "this-node", []netip.Addr{parsed}, server.Client())
	if !status.Discovered || !status.Enabled || len(status.Personalities) != 1 || status.Personalities[0].Name != "natasha" {
		t.Fatalf("status %+v", status)
	}
	if status.Personalities[0].Host != "this-node.local" {
		t.Fatalf("host label %+v", status.Personalities[0])
	}
	missed := Evaluate(context.Background(), candidates, "other-host", nil, server.Client())
	if missed.Discovered || missed.Enabled || missed.Detail == "" {
		t.Fatalf("non-matching records enabled the bridge: %+v", missed)
	}
}
