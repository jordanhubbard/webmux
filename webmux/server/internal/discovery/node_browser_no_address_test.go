package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"testing"
	"time"

	"github.com/pion/mdns/v2"
)

// An opt-in native control uses an owned random service with no hostname
// address records. It never claims a hostname, starts HTTP or modifies policy.
func TestNodeBrowserFindsServiceWithoutHostnameAddress(t *testing.T) {
	selected := os.Getenv("WEBMUX_TEST_NODE_BROWSER_INTERFACE")
	if selected == "" {
		t.Skip("explicit native node browser control only")
	}
	iface, err := net.InterfaceByName(selected)
	if err != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 {
		t.Fatal("selected native multicast interface unavailable", err)
	}
	freshID := func() string {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(id[:])
	}
	id := freshID()
	service, err := nodeService(NodeOptions{ID: id, Host: "wm-no-address-" + id, Port: 19311, TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failures := make(chan error, 2)
	publisher, err := startServiceMDNS(ctx, []mdns.ServiceInstance{service}, []net.Interface{*iface}, nil, 0, nil, func(err error) { failures <- err })
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	browser, err := StartNodes(ctx, NodeOptions{ID: freshID(), Host: "browser-fixture", Port: 19312, Browse: true, Interfaces: []string{selected}})
	if err != nil {
		t.Fatal(err)
	}
	defer browser.Close()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		candidates, changed := browser.SnapshotWithChanges(time.Now())
		for _, c := range candidates {
			if c.ClaimedID == id {
				if c.Port != 19311 || !c.TLS || c.Host != "wm-no-address-"+id+".local" {
					t.Fatal("owned service endpoint changed", c)
				}
				if err := browser.Close(); err != nil {
					t.Fatal(err)
				}
				if browser.RequestRefresh(context.Background()) {
					t.Fatal("closed browser accepted refresh")
				}
				t.Log("exact owned service found from PTR/SRV/TXT without hostname A/AAAA; browser closed")
				return
			}
		}
		select {
		case <-changed:
		case err := <-failures:
			t.Fatal("owned publisher failed", err)
		case <-deadline.C:
			t.Fatal("owned PTR/SRV/TXT service absent without hostname address records", browser.Err())
		}
	}
}
