//go:build linux

package httpapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

// Run concurrently on two native Linux hosts. Exchange their ephemeral
// manifest.json files as peer.json over the private fixture control channel.
// Relay listener-closed to the sender, then outage-observed to the recipient.
// Set WEBMUX_MANAGED_PEER_INTERFACE on both hosts to exercise mDNS enrollment.
func TestOfficialManagedCodexAcrossEnrolledNodes(t *testing.T) {
	role, dir, ip := os.Getenv("WEBMUX_MANAGED_PEER_ROLE"), os.Getenv("WEBMUX_MANAGED_PEER_DIR"), net.ParseIP(os.Getenv("WEBMUX_MANAGED_PEER_BIND"))
	if role == "" {
		t.Skip("explicit private two-host fixture only")
	}
	if (role != "sender" && role != "recipient") || !filepath.IsAbs(dir) || ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		t.Fatal("private pair requires a role, absolute directory and LAN bind address")
	}
	secret := nodeNetworkSecret(t, dir)
	deterministicCoordinationGit(t)
	runOfficialManagedSourceCreationAndRestart(t, false, false, func(s *Server, claim plane.ManagedExecution, server string, restart func() *Server) {
		ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
		defer cancel()
		requireManagedSourceGrant(t, ctx, s, claim)
		local, peer, serveController := enrollManagedPeerFixture(t, ctx, s, dir, ip, secret)
		s.StartSessionCoordination()
		if len(s.sessions.List(claim.Owner)) != 0 || !claim.Coordination {
			t.Fatal("the managed worker requires a viewer or was not granted access")
		}
		tool := managedPeerNativeTool(t, ctx, claim, server)
		view := func() plane.View {
			var result plane.View
			tool("webmux_coordination_view", map[string]any{}, &result)
			if result.Self == nil || result.Self.Ref != claim.CoordinationRef(local) || result.Self.Project == nil || result.Self.Project.ID != claim.Project {
				t.Fatal("native tool returned another session or project")
			}
			return result
		}
		act := func(input plane.Request) plane.Result {
			var result plane.Result
			tool("webmux_coordination_act", input, &result)
			return result
		}
		var target plane.Ref
		var snapshot *plane.ProjectSnapshot
		managedPeerWait(t, ctx, "same-project managed peer", func() bool {
			for _, item := range view().Peers {
				if item.Node == peer && item.State == "current" && item.Snapshot != nil && item.Snapshot.Messaging && item.Snapshot.Reservations {
					if !item.Snapshot.Valid(peer, claim.Owner, claim.Project) || len(item.Snapshot.Members) != 1 {
						t.Fatal("foreign or duplicate peer was exposed")
					}
					snapshot, target = item.Snapshot, item.Snapshot.Members[0].Ref
					return true
				}
			}
			return false
		})
		directory, err := s.serverDirectory()
		if err != nil || len(directory.Servers) != 1 {
			t.Fatal("enrolled peer directory is missing", err)
		}
		foreign, cancelForeign := context.WithTimeout(ctx, 5*time.Second)
		separate, state := s.fetchCoordinationSnapshot(foreign, coordinationPeerJob{project: "unrelated-managed-project", peer: directory.Servers[0], token: secret})
		cancelForeign()
		if state != "current" || len(separate.Members) != 0 || len(separate.Claims) != 0 || separate.Hardware != nil {
			t.Fatalf("another project received scoped managed data or had no verified response: %s", state)
		}
		t.Log("verified unrelated project isolation")
		const subject = "Review fixture overlap; the original goal retains execution authority."
		if role == "recipient" {
			claimResult := act(plane.Request{ID: "native-pair-directory", Action: "claim", Kind: "directory", Resource: "managed-pair"})
			if claimResult.Status != "claimed" {
				t.Fatalf("recipient could not publish its directory claim: %s", claimResult.Status)
			}
			var handoff plane.Message
			managedPeerWait(t, ctx, "incoming handoff", func() bool {
				for _, m := range view().Inbox {
					if m.Kind == "handoff" && m.From == target && m.To == claim.CoordinationRef(local) && m.Text == subject {
						handoff = m
						return true
					}
				}
				return false
			})
			resource := "node:" + local + ":heavy"
			busy := act(plane.Request{ID: "native-pair-local-busy", Action: "reserve", Resource: resource})
			if busy.Status != "busy" || busy.Lease != nil || busy.Fence == 0 {
				t.Fatalf("recipient could acquire the sender's live reservation: %#v", busy)
			}
			t.Log("verified local contention with the remote reservation")
			for _, action := range []string{"delivered", "acknowledge"} {
				if result := act(plane.Request{ID: "native-pair-" + action, Action: action, Record: handoff.ID}); result.Record != handoff.ID {
					t.Fatalf("recipient did not receipt the original handoff: %#v", result)
				}
			}
			originalPin := pinnedPeer(t, s).Identity
			serveController(nil)
			if err := os.WriteFile(filepath.Join(dir, "listener-closed"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			waitManagedPeerMarker(t, ctx, dir, "outage-observed")
			fresh := restart()
			serveController(fresh)
			fresh.StartSessionCoordination()
			managedPeerWait(t, ctx, "automatic managed access refresh after controller restart", func() bool {
				access, err := coordinationclient.Load()
				return err == nil && access.Endpoint == fresh.sessionCoord.endpoint
			})
			requireManagedSourceGrant(t, ctx, fresh, claim)
			retained, err := fresh.sessionCoord.service.ManagedExecutions(claim.Owner)
			if err != nil || len(retained) != 1 || retained[0] != claim || !reflect.DeepEqual(pinnedPeer(t, fresh).Identity, originalPin) {
				t.Fatal("recipient restart changed the managed execution or pinned peer", err)
			}
			restored := 0
			for _, item := range view().Inbox {
				if item.ID == handoff.ID && item.From == handoff.From && item.To == handoff.To && item.Acknowledged != nil && item.Completed == nil {
					restored++
				}
			}
			if restored != 1 {
				t.Fatal("recipient did not retain one acknowledged handoff")
			}
			stillBusy := act(plane.Request{ID: "native-pair-restarted-busy", Action: "reserve", Resource: resource})
			if stillBusy.Status != "busy" || stillBusy.Lease != nil || stillBusy.Fence != busy.Fence {
				t.Fatal("recipient restart lost the original reservation fence")
			}
			if completed := act(plane.Request{ID: "native-pair-complete", Action: "complete", Record: handoff.ID}); completed.Record != handoff.ID {
				t.Fatal("restarted recipient did not complete the original handoff")
			}
			t.Log("recipient controller restart retained the managed worker, peer pin, acknowledged handoff and active fence")
			managedPeerWait(t, ctx, "released shared reservation", func() bool {
				for _, row := range view().Resources {
					if row.ID == resource {
						return !row.Occupied
					}
				}
				return false
			})
			reassigned := act(plane.Request{ID: "native-pair-local-after-release", Action: "reserve", Resource: resource})
			if reassigned.Status != "reserved" || reassigned.Lease == nil || !reassigned.Lease.Current || reassigned.Fence <= busy.Fence {
				t.Fatalf("the recipient did not acquire a newer fence after release: %#v", reassigned)
			}
			if released := act(plane.Request{ID: "native-pair-release-local", Action: "release-reservation", Resource: resource, Record: reassigned.Record, Fence: reassigned.Fence}); released.Status != "released" {
				t.Fatalf("the recipient did not release its own reservation: %#v", released)
			}
			return
		}
		managedPeerWait(t, ctx, "remote directory claim", func() bool {
			for _, item := range view().Peers {
				if item.Node == peer && item.Snapshot != nil && len(item.Snapshot.Claims) != 0 {
					return true
				}
			}
			return false
		})
		if conflict := act(plane.Request{ID: "native-pair-claim-file", Action: "claim", Kind: "file", Resource: "managed-pair/file.go"}); conflict.Status != "claimed" || len(conflict.Conflicts) != 1 || conflict.Conflicts[0].Actor != target {
			t.Fatalf("the overlapping managed claim was not reported: %#v", conflict)
		}
		t.Log("verified overlapping file and directory claims")
		resource := "node:" + peer + ":heavy"
		reserve := plane.Request{ID: "native-pair-reserve", Action: "reserve", Resource: resource, Target: &target}
		var lease plane.Result
		managedPeerWait(t, ctx, "initial remote reservation", func() bool {
			lease = act(reserve)
			return lease.Status == "reserved" && lease.Lease != nil && lease.Lease.Current
		})
		intent := plane.Request{ID: "native-pair-send-handoff", Action: "message", Kind: "handoff", Text: subject, Target: &target}
		sent := act(intent)
		if sent.Record == "" || sent.Transport != "pending" {
			t.Fatalf("the managed handoff was not admitted: %#v", sent)
		}
		waitManagedPeerMarker(t, ctx, dir, "listener-closed")
		managedPeerWait(t, ctx, "recipient transport outage", func() bool {
			for _, item := range view().Peers {
				if item.Node == peer && item.State == "unavailable" {
					if item.Snapshot != nil {
						t.Fatal("the offline recipient still exposes a current snapshot")
					}
					return true
				}
			}
			return false
		})
		offline := intent
		offline.ID = "native-pair-offline-handoff"
		if refused := act(offline); refused.Status != "peer-unavailable" || refused.Record != "" {
			t.Fatalf("the offline recipient admitted new work: %#v", refused)
		}
		if err := os.WriteFile(filepath.Join(dir, "outage-observed"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		managedPeerWait(t, ctx, "recipient-confirmed handoff", func() bool {
			for _, m := range view().Outbox {
				if m.ID == sent.Record && m.State == "completed" && m.Acknowledged != nil && m.Completed != nil {
					return true
				}
			}
			return false
		})
		if released := act(plane.Request{ID: "native-pair-release", Action: "release-reservation", Resource: resource, Record: lease.Record, Fence: lease.Fence, Target: &target}); released.Status != "released" {
			t.Fatalf("remote release did not retain its fence: %#v", released)
		}
		if old := act(reserve); old.Lease == nil || old.Lease.Current {
			t.Fatalf("the released grant authorized another start: %#v", old)
		}
		t.Log("verified a released reservation receipt could not authorize work")
		if snapshot.SourceNode != local || snapshot.SourceOwner != claim.Owner {
			t.Fatal("remote grant was not pinned to the calling node and account")
		}
		managedPeerWait(t, ctx, "unavailable peer without disclosure", func() bool {
			for _, item := range view().Peers {
				if item.Node == peer && item.State == "unavailable" {
					if item.Snapshot != nil {
						t.Fatal("unavailable peer exposed a current snapshot")
					}
					return true
				}
			}
			return false
		})
		intent.ID = "native-pair-unavailable-handoff"
		if refused := act(intent); refused.Status != "peer-unavailable" || refused.Record != "" {
			t.Fatalf("an unavailable peer admitted a new handoff: %#v", refused)
		}
	})
}

func waitManagedPeerMarker(t *testing.T, ctx context.Context, dir, marker string) {
	t.Helper()
	managedPeerWait(t, ctx, marker, func() bool {
		_, err := os.Stat(filepath.Join(dir, marker))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return err == nil
	})
}

func managedPeerWait(t *testing.T, ctx context.Context, phase string, check func() bool) {
	t.Helper()
	timer := time.NewTicker(400 * time.Millisecond)
	defer timer.Stop()
	for !check() {
		select {
		case <-ctx.Done():
			t.Fatal("waiting for " + phase)
		case <-timer.C:
		}
	}
	t.Log("verified " + phase)
}

func enrollManagedPeerFixture(t *testing.T, ctx context.Context, s *Server, dir string, ip net.IP, secret string) (local, peer string, serveController func(*Server)) {
	t.Helper()
	local, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{ip}}
	var hostname string
	if iface := os.Getenv("WEBMUX_MANAGED_PEER_INTERFACE"); iface != "" {
		hostname, err = os.Hostname()
		if err != nil {
			t.Fatal(err)
		}
		hostname = strings.TrimSuffix(strings.ToLower(hostname), ".")
		if !strings.HasSuffix(hostname, ".local") {
			hostname += ".local"
		}
		cert.DNSNames = []string{hostname}
		policy, err := discovery.LoadNodePolicy(s.store)
		if err != nil {
			t.Fatal(err)
		}
		policy.Browse, policy.Advertise, policy.Interfaces = true, true, []string{iface}
		if err := s.store.WriteConfig("node-discovery.yaml", policy); err != nil {
			t.Fatal(err)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	port := listener.Addr().(*net.TCPAddr).Port
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	serve := func(controller *Server, listener net.Listener) *http.Server {
		serv := &http.Server{Handler: controller.Handler(), ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = serv.Serve(tls.NewListener(listener, tlsConfig)) }()
		return serv
	}
	serv := serve(s, listener)
	t.Cleanup(func() {
		if serv != nil {
			_ = serv.Close()
		}
	})
	startDiscovery := func(controller *Server) {
		if hostname == "" {
			return
		}
		select {
		case <-controller.StartNodeDiscovery(hostname, 0, port, ip.String()):
		case <-ctx.Done():
			t.Fatal("private listener discovery did not start")
		}
	}
	startDiscovery(s)
	manifest := nodeNetworkManifest{Original: "https://" + address, NodeID: local, Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "manifest.tmp"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "manifest.tmp"), filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	var remote nodeNetworkManifest
	managedPeerWait(t, ctx, "remote fixture manifest", func() bool {
		data, err := os.ReadFile(filepath.Join(dir, "peer.json"))
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err != nil || json.Unmarshal(data, &remote) != nil || remote.NodeID == local {
			t.Fatal("malformed or self-referencing remote fixture manifest", err)
		}
		return true
	})
	s.peerRoots = x509.NewCertPool()
	if !s.peerRoots.AppendCertsFromPEM([]byte(remote.Certificate)) {
		t.Fatal("missing the remote fixture TLS root")
	}
	grant := serverGrant{ID: "pair", Owner: "owner", Credential: secret, Coordination: true, CoordinationMessages: true, CoordinationReservations: true, SourceNode: remote.NodeID, SourceOwner: "owner"}
	federationConfig(t, s, serverDirectory{Version: 1, Grants: []serverGrant{grant}})
	admin := token(t, s, "owner")
	h := s.Handler()
	endpoint := remote.Original
	save := map[string]any{"name": "Native managed peer", "url": endpoint, "credential": secret}
	if hostname != "" {
		endpoint = nativePairDiscoveredEndpoint(t, s, h, admin, nativePairManifest{URL: remote.Original, Node: remote.NodeID})
		save["url"], save["expected_node_id"] = endpoint, remote.NodeID
		// The discovery assertion matches the exact fixture address. Use that
		// address for the unauthenticated control without relying on host DNS.
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: s.peerRoots}}, Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get(remote.Original + "/api/sessions")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("discovery without a grant returned HTTP %d for session inventory", resp.StatusCode)
		}
		t.Log("verified exact discovery candidate and unauthenticated session refusal")
	}
	requireStatus(t, request(h, "PUT", "/api/servers/remote", directoryJSON(save), admin), http.StatusNoContent)
	enrollment, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var previous int
	managedPeerWait(t, enrollment, "pinned TLS peer enrollment", func() bool {
		out := request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin)
		if out.Code != 204 && out.Code != previous {
			t.Logf("peer enrollment HTTP %d: %s", out.Code, out.Body.String())
			previous = out.Code
		}
		return out.Code == 204
	})
	body := directoryJSON(map[string]any{"name": "Native managed peer", "url": endpoint, "coordination_owner": "owner", "coordination_messages": true, "coordination_reservations": true})
	requireStatus(t, request(h, "PUT", "/api/servers/remote", body, admin), http.StatusNoContent)
	pin := pinnedPeer(t, s).Identity
	if pin.NodeID != remote.NodeID || pin.Owner != "owner" {
		t.Fatal("enrollment did not pin the fixture peer and account")
	}
	return local, remote.NodeID, func(controller *Server) {
		if controller == nil {
			if err := serv.Close(); err != nil {
				t.Fatal(err)
			}
			serv = nil
			return
		}
		rebound, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal("could not reopen the original peer address:", err)
		}
		controller.peerRoots = s.peerRoots
		serv = serve(controller, rebound)
		startDiscovery(controller)
	}
}

func managedPeerNativeTool(t *testing.T, ctx context.Context, claim plane.ManagedExecution, server string) func(string, any, any) {
	t.Helper()
	socket := filepath.Join(os.Getenv("WEBMUX_MANAGED_PEER_DIR"), "native-client.sock")
	if err := os.Symlink(claim.Socket, socket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(socket) })
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	deadline, _ := ctx.Deadline()
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	id := 0
	call := func(method string, params any) json.RawMessage {
		t.Helper()
		id++
		if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 1000; i++ {
			var reply struct {
				ID     int             `json:"id"`
				Error  json.RawMessage `json:"error"`
				Result json.RawMessage `json:"result"`
			}
			if err := conn.ReadJSON(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.ID != id {
				continue
			}
			if len(reply.Error) != 0 {
				t.Fatalf("native app-server rejected %s: %s", method, reply.Error)
			}
			return reply.Result
		}
		t.Fatalf("native app-server did not respond to %s", method)
		return nil
	}
	call("initialize", map[string]any{"clientInfo": map[string]string{"name": "webmux-native-peer-fixture", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err := conn.WriteJSON(map[string]any{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	return func(name string, args, result any) {
		t.Helper()
		raw := call("mcpServer/tool/call", map[string]any{"threadId": claim.Thread, "server": server, "tool": name, "arguments": args})
		var reply struct {
			Structured json.RawMessage `json:"structuredContent"`
			Content    []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		// The helper attaches the durable conflict or lease receipt as a
		// second text entry when it marks the operation as a tool error.
		if len(reply.Structured) == 0 && len(reply.Content) == 2 && json.Valid([]byte(reply.Content[1].Text)) {
			reply.Structured = json.RawMessage(reply.Content[1].Text)
		}
		if err := json.Unmarshal(reply.Structured, result); err != nil {
			t.Fatal(fmt.Errorf("native MCP tool %s did not return its scoped result: %s: %w", name, raw, err))
		}
	}
}
