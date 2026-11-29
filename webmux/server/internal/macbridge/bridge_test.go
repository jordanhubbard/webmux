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
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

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
			}, item.host, nil)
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
	status := Evaluate(context.Background(), candidates, "unrelated", []netip.Addr{parsed}, server.Client())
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
