package httpapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func peerTrustFixture(t *testing.T) ([]byte, tls.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "isolated WebMux peer CA"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "isolated peer"}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}

func TestPrivatePeerRootsLoadAtStartupAndKeepVerifiedTLSProof(t *testing.T) {
	a, _ := fixture(t, "local")
	b, bh := fixture(t, "local")
	federationAccounts(t, b)
	secret := strings.Repeat("private-peer-owner-", 3)
	federationConfig(t, b, serverDirectory{Version: 1, Grants: []serverGrant{{ID: "private-fleet", Owner: "owner", Credential: secret}}})
	anchors, certificate := peerTrustFixture(t)
	remote := httptest.NewUnstartedServer(bh)
	remote.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}}
	remote.StartTLS()
	defer remote.Close()
	peer := serverPeer{URL: remote.URL}
	if conn, _, err := dialNodePeer(context.Background(), peer, secret, nil); err == nil {
		conn.Close()
		t.Fatal("OS trust accepted an uninstalled private CA")
	}
	if err := os.WriteFile(a.store.ConfigPath("tls/peer-roots.pem"), anchors, 0600); err != nil {
		t.Fatal(err)
	}
	store := a.store
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := New(store, Options{Name: "restored-private-fleet"})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	connection, identity, err := dialNodePeer(context.Background(), peer, secret, restored.peerRoots)
	if err != nil {
		t.Fatal("saved application roots did not permit actual TLS/channel proof", err)
	}
	connection.Close()
	if !validNodePin(identity) || identity.Owner != "owner" {
		t.Fatal("missing account/node/key proof", identity)
	}
	peer.Identity = identity
	peer.Identity.TLSKey = strings.Repeat("0", 64)
	if conn, _, err := dialNodePeer(context.Background(), peer, secret, restored.peerRoots); err == nil {
		conn.Close()
		t.Fatal("custom CA bypassed exact TLS key pin")
	}
	peer.Identity = identity
	if conn, _, err := dialNodePeer(context.Background(), peer, "wrong-owner-credential", restored.peerRoots); err == nil {
		conn.Close()
		t.Fatal("custom CA bypassed owner grant")
	}
}

func TestPrivatePeerRootsRejectAmbiguousOrUnprotectedInput(t *testing.T) {
	s, _ := fixture(t, "local")
	if roots, err := loadPeerRoots(s.store); err != nil || roots != nil {
		t.Fatal("absent file changed default trust", roots, err)
	}
	anchors, leaf := peerTrustFixture(t)
	for _, data := range [][]byte{nil, []byte("not PEM"), append([]byte("untrusted preamble\n"), anchors...), append(append([]byte{}, anchors...), []byte("trailing junk")...), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("no")}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Certificate[0]}), []byte(strings.Repeat(string(anchors), 17)), []byte(strings.Repeat("x", (64<<10)+1))} {
		if _, err := parsePeerRoots(data); err == nil {
			t.Fatal("invalid trust bundle accepted")
		}
	}
	name := s.store.ConfigPath("tls/peer-roots.pem")
	if err := os.WriteFile(name, anchors, 0600); err != nil {
		t.Fatal(err)
	}
	if roots, err := loadPeerRoots(s.store); err != nil || roots == nil {
		t.Fatal(roots, err)
	}
	if err := os.Rename(name, name+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name+".original", name); err == nil {
		if _, err := loadPeerRoots(s.store); err == nil {
			t.Fatal("trust-anchor symlink accepted")
		}
	}
}
