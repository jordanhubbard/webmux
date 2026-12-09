package main

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestLiveListenerIsNotAvailable(t *testing.T) {
	for _, address := range []probeAddress{{"tcp4", "127.0.0.1"}, {"tcp4", "0.0.0.0"}, {"tcp6", "::1"}, {"tcp6", "::"}, {"tcp", ""}, {"tcp", "0.0.0.0"}} {
		t.Run(address.network+"/"+address.host, func(t *testing.T) {
			owner, err := net.Listen(address.network, net.JoinHostPort(address.host, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			port := owner.Addr().(*net.TCPAddr).Port
			if got, err := findFreePort(port, 1); err == nil || got != 0 {
				t.Fatalf("live listener admitted: port=%d, error=%v", got, err)
			}
			host := "127.0.0.1"
			if address.network == "tcp6" {
				host = "::1"
			}
			client, err := net.DialTimeout(address.network, net.JoinHostPort(host, strconv.Itoa(port)), 2*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := owner.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			accepted, err := owner.Accept()
			if err != nil {
				t.Fatal("probe disturbed the original listener:", err)
			}
			accepted.Close()
		})
	}
}

func TestRecentlyClosedListenerRetainsPreferredPort(t *testing.T) {
	for _, address := range []probeAddress{{"tcp4", "127.0.0.1"}, {"tcp6", "::1"}, {"tcp", ""}} {
		t.Run(address.network, func(t *testing.T) {
			testClosedListener(t, address)
		})
	}
}

func testClosedListener(t *testing.T, address probeAddress) {
	t.Helper()
	testClosedListenerFrom(t, address, 0)
}

func testClosedListenerFrom(t *testing.T, address probeAddress, firstCandidate int) int {
	t.Helper()
	owner := listenOnUnclaimedTestPort(t, address, firstCandidate)
	defer owner.Close()
	port := owner.Addr().(*net.TCPAddr).Port
	host, network := "127.0.0.1", "tcp4"
	if address.network == "tcp6" {
		host, network = "::1", "tcp6"
	}
	client, err := net.DialTCP(network, nil, &net.TCPAddr{IP: net.ParseIP(host), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := owner.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	accepted, err := owner.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	if err := accepted.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(client); err != nil {
		t.Fatal(err)
	}
	accepted.Close()
	client.Close()
	owner.Close()
	if got, err := findFreePort(port, 1); err != nil || got != port {
		t.Fatalf("closed listener moved: got=%d, want=%d, error=%v", got, port, err)
	}
	return port
}

// An ephemeral port is free only in the requested address/family. Allocate the
// fixture on a globally unclaimed candidate before exercising the original
// connection/close/TIME_WAIT assertion. Never retry that assertion or interfere
// with an existing owner to make the candidate available.
func listenOnUnclaimedTestPort(t *testing.T, address probeAddress, firstCandidate int) *net.TCPListener {
	t.Helper()
	probes, err := localProbeAddresses()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 20; attempt++ {
		candidate, err := net.ListenTCP(address.network, &net.TCPAddr{IP: net.ParseIP(address.host), Port: firstCandidate})
		if err != nil {
			t.Fatal(err)
		}
		firstCandidate = 0
		port := candidate.Addr().(*net.TCPAddr).Port
		if err := candidate.Close(); err != nil {
			t.Fatal(err)
		}
		if !portAvailable(port, probes) {
			continue
		}
		owner, err := net.ListenTCP(address.network, &net.TCPAddr{IP: net.ParseIP(address.host), Port: port})
		if err != nil {
			t.Fatal("fixture candidate changed before ownership:", err)
		}
		return owner
	}
	t.Fatal("could not allocate a globally unclaimed fixture port within 20 candidates")
	return nil
}

func TestClosedIPv6FixtureRespectsLiveIPv4Owner(t *testing.T) {
	owner, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	occupied := owner.Addr().(*net.TCPAddr).Port
	if chosen := testClosedListenerFrom(t, probeAddress{"tcp6", "::1"}, occupied); chosen == occupied {
		t.Fatal("fixture chose an IPv6 port with a live IPv4 owner")
	}
	if got, err := findFreePort(occupied, 1); err == nil || got != 0 {
		t.Fatalf("cross-family live listener admitted: port=%d, error=%v", got, err)
	}
	// The fixture must neither close nor intercept traffic to the other owner.
	client, err := net.DialTimeout("tcp4", owner.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := owner.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	accepted, err := owner.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	if err := accepted.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := accepted.Write([]byte{0x5a}); err != nil {
		t.Fatal(err)
	}
	var received [1]byte
	if _, err := io.ReadFull(client, received[:]); err != nil || received[0] != 0x5a {
		t.Fatal("other-family owner traffic was disturbed", received, err)
	}
}

func TestInvalidPortDoesNotProduceAListener(t *testing.T) {
	for _, args := range [][]string{nil, {"0"}, {"-1"}, {"65536"}, {"private-value"}, {"80", "extra"}} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Fatalf("invalid argument admitted: %v, output=%q, error=%v", args, stdout.String(), err)
		}
	}
}

func TestProbesNeverInterceptExistingOwnerTraffic(t *testing.T) {
	for _, address := range []probeAddress{{"tcp4", "127.0.0.1"}, {"tcp4", "0.0.0.0"}, {"tcp6", "::1"}, {"tcp6", "::"}, {"tcp", ""}} {
		t.Run(address.network+"/"+address.host, func(t *testing.T) {
			owner, err := net.Listen(address.network, net.JoinHostPort(address.host, "0"))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					connection, err := owner.Accept()
					if err != nil {
						return
					}
					connection.Write([]byte{0x5a})
					connection.Close()
				}
			}()
			defer func() { owner.Close(); <-done }()
			port := owner.Addr().(*net.TCPAddr).Port
			probes, err := localProbeAddresses()
			if err != nil {
				t.Fatal(err)
			}
			host, network := "127.0.0.1", "tcp4"
			if address.network == "tcp6" {
				host, network = "::1", "tcp6"
			}
			// Hold every successful native probe open while traffic must reach
			// the original listener, making a temporary takeover observable.
			listen := func(probeNetwork, endpoint string) (net.Listener, error) {
				probe, err := net.Listen(probeNetwork, endpoint)
				if err != nil {
					return nil, err
				}
				client, err := net.DialTimeout(network, net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
				if err == nil {
					defer client.Close()
					client.SetReadDeadline(time.Now().Add(time.Second))
					var token [1]byte
					_, err = io.ReadFull(client, token[:])
					if err == nil && token[0] != 0x5a {
						err = fmt.Errorf("wrong owner token")
					}
				}
				if err != nil {
					probe.Close()
					t.Errorf("probe interrupted the original listener: %v", err)
					return nil, err
				}
				return probe, nil
			}
			if probePort(port, probes, listen) {
				t.Fatal("live owner was admitted")
			}
		})
	}
}
