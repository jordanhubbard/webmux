package main

import (
	"bytes"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestLiveListenerIsNotAvailable(t *testing.T) {
	for _, address := range []probeAddress{{"tcp4", "127.0.0.1"}, {"tcp4", "0.0.0.0"}, {"tcp6", "::1"}, {"tcp6", "::"}} {
		t.Run(address.host, func(t *testing.T) {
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
	owner, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	port := owner.Addr().(*net.TCPAddr).Port
	client, err := net.DialTCP("tcp4", nil, owner.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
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
}

func TestInvalidPortDoesNotProduceAListener(t *testing.T) {
	for _, args := range [][]string{nil, {"0"}, {"-1"}, {"65536"}, {"private-value"}, {"80", "extra"}} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Fatalf("invalid argument admitted: %v, output=%q, error=%v", args, stdout.String(), err)
		}
	}
}
