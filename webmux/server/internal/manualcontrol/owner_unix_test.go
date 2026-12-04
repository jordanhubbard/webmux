//go:build unix

package manualcontrol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Owner, string, <-chan struct{}) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	o, err := Begin(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { o.Close() })
	s := httptest.NewServer(o.Wrap(http.NotFoundHandler()))
	t.Cleanup(s.Close)
	stopped := make(chan struct{})
	if err := o.Publish(s.URL, func() { close(stopped) }); err != nil {
		t.Fatal(err)
	}
	return o, s.URL, stopped
}

func connect(t *testing.T, endpoint string) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.DialTimeout("tcp", strings.TrimPrefix(endpoint, "http://"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", Path, Contract)
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, "101 Switching Protocols") {
		t.Fatal("private upgrade failed", line, err)
	}
	for {
		line, err = r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	return c, r
}

func send(t *testing.T, c net.Conn, values ...string) {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
}

func receive(t *testing.T, r *bufio.Reader) []any {
	t.Helper()
	line, err := r.ReadString('\n')
	var values []any
	if err != nil || json.Unmarshal([]byte(line), &values) != nil {
		t.Fatal("private response unavailable", err)
	}
	return values
}

func probe(t *testing.T, o *Owner, c net.Conn, r *bufio.Reader, challenge string) {
	t.Helper()
	send(t, c, "probe", o.instance, challenge)
	got := receive(t, r)
	if len(got) != 6 || got[0] != "proof" || got[1] != o.instance || got[2] != float64(os.Getpid()) || got[3] != o.home || got[4] != challenge || got[5] != o.proof("proof", challenge) {
		t.Fatal("live proof was not bound to the original instance/home/PID/challenge")
	}
}

func TestPrivateControlProvesOwnerAndStopsOnlyThroughOwnedCallback(t *testing.T) {
	o, endpoint, stopped := fixture(t)
	c, r := connect(t, endpoint)
	challenge := strings.Repeat("ab", 32)
	probe(t, o, c, r, challenge)
	select {
	case <-stopped:
		t.Fatal("observation stopped the server")
	default:
	}
	send(t, c, "stop", o.instance, challenge, o.proof("stop", challenge))
	got := receive(t, r)
	if len(got) != 4 || got[0] != "stopping" || got[3] != o.proof("stopping", challenge) {
		t.Fatal("missing authenticated stop acknowledgement")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("owned cancellation was not requested")
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	got = receive(t, r)
	if len(got) != 4 || got[0] != "stopped" || got[3] != o.proof("stopped", challenge) {
		t.Fatal("missing authenticated final completion")
	}
	for _, name := range []string{Record, ".webmux.pid"} {
		if _, err := os.Lstat(filepath.Join(o.home, name)); !os.IsNotExist(err) {
			t.Fatal("owned shutdown retained a control file", name, err)
		}
	}
}

func TestCompetingBeginPreservesCurrentOwnerAndPID(t *testing.T) {
	o, _, _ := fixture(t)
	before := make(map[string][]byte)
	for _, name := range []string{Record, ".webmux.pid"} {
		var err error
		before[name], err = os.ReadFile(filepath.Join(o.home, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	other, err := Begin(o.home)
	if err == nil || other != nil {
		t.Fatal("competing start acquired an active home")
	}
	for name, raw := range before {
		after, err := os.ReadFile(filepath.Join(o.home, name))
		if err != nil || !bytes.Equal(raw, after) {
			t.Fatal("competing start changed the current owner", name, err)
		}
	}
}

func TestClosePreservesReplacedPIDFileEvenWithIdenticalContents(t *testing.T) {
	o, _, _ := fixture(t)
	name := filepath.Join(o.home, ".webmux.pid")
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name+".replacement", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+".replacement", name); err != nil {
		t.Fatal(err)
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("replacement PID file was removed or changed", err)
	}
}

func TestPrivateControlRefusesForeignOrReplayedProof(t *testing.T) {
	for _, kind := range []string{"wrong-instance", "wrong-challenge", "proof-domain", "wrong-key", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			o, endpoint, stopped := fixture(t)
			c, r := connect(t, endpoint)
			challenge := strings.Repeat("ab", 32)
			probe(t, o, c, r, challenge)
			instance, signature := o.instance, o.proof("stop", challenge)
			switch kind {
			case "wrong-instance":
				instance = strings.Repeat("00", 16)
			case "wrong-challenge":
				challenge = strings.Repeat("cd", 32)
			case "proof-domain":
				signature = o.proof("proof", challenge)
			case "wrong-key":
				signature = strings.Repeat("00", 32)
			case "oversized":
				c.Write(bytes.Repeat([]byte{'x'}, maxFrame+1))
			}
			if kind != "oversized" {
				send(t, c, "stop", instance, challenge, signature)
			}
			if _, err := r.ReadString('\n'); err == nil {
				t.Fatal("invalid owner proof was accepted")
			}
			select {
			case <-stopped:
				t.Fatal("invalid owner proof requested shutdown")
			default:
			}
		})
	}
}

func TestPrivateControlRefusesReplacedOwnerRecordAndPreservesReplacement(t *testing.T) {
	o, endpoint, stopped := fixture(t)
	c, r := connect(t, endpoint)
	challenge := strings.Repeat("ab", 32)
	probe(t, o, c, r, challenge)
	newFile := filepath.Join(o.home, "replacement")
	if err := os.WriteFile(newFile, o.record, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newFile, filepath.Join(o.home, Record)); err != nil {
		t.Fatal(err)
	}
	send(t, c, "stop", o.instance, challenge, o.proof("stop", challenge))
	if _, err := r.ReadString('\n'); err == nil {
		t.Fatal("replaced publication remained current")
	}
	select {
	case <-stopped:
		t.Fatal("replaced publication requested shutdown")
	default:
	}
	o.Close()
	if raw, err := os.ReadFile(filepath.Join(o.home, Record)); err != nil || !bytes.Equal(raw, o.record) {
		t.Fatal("closing the old owner removed or changed its replacement")
	}
}

func TestPrivateControlRefusesUnsafeHomeAndExistingRecord(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0777); err != nil {
		t.Fatal(err)
	}
	if o, err := Begin(home); err == nil {
		o.Close()
		t.Fatal("world-writable owner home accepted")
	}
	os.Chmod(home, 0700)
	target := filepath.Join(home, "retained")
	os.WriteFile(target, []byte("retained"), 0600)
	if err := os.Symlink(target, filepath.Join(home, Record)); err != nil {
		t.Fatal(err)
	}
	if o, err := Begin(home); err == nil {
		o.Close()
		t.Fatal("preexisting owner/symlink was overwritten")
	}
	if raw, _ := os.ReadFile(target); string(raw) != "retained" {
		t.Fatal("preexisting data changed")
	}
}
