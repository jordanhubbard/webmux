package discovery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pion/mdns/v2"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// TestNodeNativeSpoofedEndpoint is an opt-in, bounded adversarial endpoint for
// the two-host application qualifier. It knows only the fixture's public node
// claim and its own independent TLS key, never the enrolled grant/key. Counters
// contain no header values, bodies, addresses or account/session identifiers.
// Per-run salted source fingerprints correlate the TLS-only positive control
// with later attempts without assuming a listener address is the egress source.
func TestNodeNativeSpoofedEndpoint(t *testing.T) {
	output := os.Getenv("WEBMUX_TEST_SPOOF_OUTPUT")
	if output == "" {
		t.Skip("explicit native two-host spoofed-announcement fixture only")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Fatal("native spoofed endpoint currently qualifies Linux/macOS only")
	}
	if !filepath.IsAbs(output) || os.Getenv("NATIVE_APP_GRANT") != "" {
		t.Fatal("fresh private absolute output and no enrolled grant required")
	}
	id, host := os.Getenv("WEBMUX_TEST_SPOOF_ID"), os.Getenv("WEBMUX_TEST_SPOOF_HOST")
	bind := os.Getenv("WEBMUX_TEST_SPOOF_BIND")
	controller := net.ParseIP(os.Getenv("WEBMUX_TEST_SPOOF_CONTROLLER"))
	port, err := strconv.Atoi(os.Getenv("WEBMUX_TEST_SPOOF_PORT"))
	if err != nil || port < 1 || port > 65535 || !ValidNodeID(id) || controller == nil {
		t.Fatal("explicit owned node claim, controller address and listener required")
	}
	if _, err := nodeListenAddress(bind); err != nil || bind == "" || net.ParseIP(bind).IsUnspecified() {
		t.Fatal("explicit native LAN listener required")
	}
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(output)
	certificate, err := tls.LoadX509KeyPair(filepath.Join(parent, "spoofed-cert.pem"), filepath.Join(parent, "spoofed-key.pem"))
	if err != nil {
		t.Fatal("owned independent fixture TLS material unavailable")
	}
	type observation struct {
		Ready                         bool           `json:"ready"`
		AnnouncementPackets           int            `json:"announcementPackets"`
		ControllerCertificateRequests int            `json:"controllerCertificateRequests"`
		CertificateRequestsBySource   map[string]int `json:"certificateRequestsBySource"`
		Requests                      int            `json:"requests"`
		AuthorizationHeaders          int            `json:"authorizationHeaders"`
		ProxyAuthorizationHeaders     int            `json:"proxyAuthorizationHeaders"`
		Cookies                       int            `json:"cookies"`
		Closed                        bool           `json:"closed"`
	}
	var mu sync.Mutex
	state := observation{CertificateRequestsBySource: map[string]int{}}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	update := func(change func(*observation)) error {
		mu.Lock()
		defer mu.Unlock()
		change(&state)
		data, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			return err
		}
		staging := filepath.Join(output, "observation.new")
		if err := os.WriteFile(staging, append(data, '\n'), 0600); err != nil {
			return err
		}
		return os.Rename(staging, filepath.Join(output, "observation.json"))
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       3 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       3 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			remote, _, err := net.SplitHostPort(hello.Conn.RemoteAddr().String())
			if err != nil {
				return nil, err
			}
			digest := sha256.New()
			_, _ = digest.Write(salt[:])
			_, _ = digest.Write([]byte(remote))
			source := hex.EncodeToString(digest.Sum(nil))
			if err := update(func(s *observation) {
				s.CertificateRequestsBySource[source]++
				if net.ParseIP(remote).Equal(controller) {
					s.ControllerCertificateRequests++
				}
			}); err != nil {
				return nil, err
			}
			return &certificate, nil
		}},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := update(func(s *observation) {
				s.Requests++
				if r.Header.Get("Authorization") != "" {
					s.AuthorizationHeaders++
				}
				if r.Header.Get("Proxy-Authorization") != "" {
					s.ProxyAuthorizationHeaders++
				}
				if r.Header.Get("Cookie") != "" {
					s.Cookies++
				}
			}); err != nil {
				t.Error("cannot retain value-free observation")
			}
			http.Error(w, "owned adversarial fixture refuses requests", http.StatusForbidden)
		}),
	}
	served := make(chan error, 1)
	go func() { served <- server.ServeTLS(listener, "", "") }()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			t.Error(err)
			_ = server.Close()
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			t.Error("adversarial listener ended unexpectedly")
		}
		if err := update(func(s *observation) { s.Closed = true }); err != nil {
			t.Error(err)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	options := NodeOptions{ListenAddress: bind, ID: id, Host: host, Port: port, TLS: true, Advertise: true}
	if selected := os.Getenv("WEBMUX_TEST_SPOOF_INTERFACE"); selected != "" {
		options.Interfaces = []string{selected}
	}
	advertiser, err := StartNodes(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := advertiser.Close(); err != nil {
			t.Error(err)
		}
	}()
	// The production Linux publisher answers queries; startup does not itself
	// send an unsolicited announcement. This adversary deliberately emits real
	// forged PTR/SRV/TXT packets instead of waiting for the periodic query phase.
	service, err := nodeService(options)
	if err != nil {
		t.Fatal(err)
	}
	query, err := ptrQuery(NodeService + ".local.")
	if err != nil {
		t.Fatal(err)
	}
	wire, _, ok := responseToQuery([]mdns.ServiceInstance{service}, query, &net.UDPAddr{Port: mdnsPort})
	if !ok {
		t.Fatal("cannot construct owned service-only forged announcement")
	}
	var selected []net.Interface
	if name := os.Getenv("WEBMUX_TEST_SPOOF_INTERFACE"); name != "" {
		iface, err := net.InterfaceByName(name)
		if err != nil {
			t.Fatal(err)
		}
		selected = []net.Interface{*iface}
	}
	selected, err = multicastInterfaces(selected)
	if err != nil {
		t.Fatal(err)
	}
	address := net.ParseIP(bind)
	var index int
	for _, iface := range selected {
		addresses, err := iface.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range addresses {
			ip, _, err := net.ParseCIDR(entry.String())
			if err == nil && ip.Equal(address) {
				index = iface.Index
			}
		}
	}
	if index == 0 {
		t.Fatal("owned listener is outside selected multicast interfaces")
	}
	network, wildcard := "udp6", mdns.DefaultAddressIPv6
	destination := &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: mdnsPort}
	if address.To4() != nil {
		network, wildcard = "udp4", mdns.DefaultAddressIPv4
		destination.IP = net.ParseIP("224.0.0.251")
	} else {
		iface, err := net.InterfaceByIndex(index)
		if err != nil {
			t.Fatal(err)
		}
		destination.Zone = iface.Name
	}
	sender, err := listenMDNS(network, wildcard)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	if address.To4() != nil {
		if err := ipv4.NewPacketConn(sender).SetMulticastTTL(255); err != nil {
			t.Fatal(err)
		}
	} else if err := ipv6.NewPacketConn(sender).SetMulticastHopLimit(255); err != nil {
		t.Fatal(err)
	}
	announce := func() {
		t.Helper()
		if err := sender.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		n, _, err := sender.WriteMsgUDP(wire, serviceSourceControl(address, index), destination)
		if err != nil || n != len(wire) {
			t.Fatal("owned forged announcement send failed")
		}
		if err := update(func(s *observation) { s.AnnouncementPackets++ }); err != nil {
			t.Fatal(err)
		}
	}
	announce()
	if err := update(func(s *observation) { s.Ready = true }); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			announce()
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("adversarial fixture exceeded its 60-second owner lifetime")
			}
			return
		}
	}
}
