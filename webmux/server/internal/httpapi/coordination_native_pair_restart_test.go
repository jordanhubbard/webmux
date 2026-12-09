package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func captureNativePairRestartEvidence(next http.Handler, directory, secret string) http.Handler {
	var handoff, reserve, release, active sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := coordinationMessageExchangeLimit
		switch r.URL.Path {
		case coordinationMessagesPath:
		case coordinationReservationsPath:
			limit = 32 << 10
		default:
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodPost &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) == 1 {
			data, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
			_ = r.Body.Close()
			if err != nil || len(data) > limit {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			save := func(once *sync.Once, filename string) {
				once.Do(func() {
					_ = os.WriteFile(filepath.Join(directory, filename), data, 0600)
				})
			}
			switch r.URL.Path {
			case coordinationMessagesPath:
				var input coordinationMessageExchange
				if json.Unmarshal(data, &input) == nil && input.Operation == "admit" && input.Envelope.Kind == "handoff" {
					save(&handoff, "handoff-wire.json")
				}
			case coordinationReservationsPath:
				var input reservationExchange
				if json.Unmarshal(data, &input) == nil && input.Operation == "admit" {
					switch input.Envelope.Request.Action {
					case "reserve":
						if input.Envelope.Request.ID == "pair-reviewer-active-restart-reserve" {
							save(&active, "active-reserve-wire.json")
						} else {
							save(&reserve, "reserve-wire.json")
						}
					case "release-reservation":
						save(&release, "release-wire.json")
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func nativePairReadEvidence(t *testing.T, directory, filename string, output any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, filename))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, output); err != nil {
		t.Fatal(err)
	}
}

func nativePairStatus(t *testing.T, server *httptest.Server, route, node, owner, secret string, input, output any) {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+route, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = nodeScopeHeaders(serverPeer{Identity: nodeIdentity{NodeID: node, Owner: owner}}, secret)
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authenticated status read of %s returned HTTP %d", route, response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(output); err != nil {
		t.Fatal(err)
	}
}

type nativePairRestartReceipts struct {
	Handoff plane.RemoteReceipt     `json:"handoff"`
	Reserve plane.ReservationReply  `json:"reserve"`
	Release plane.ReservationReply  `json:"release"`
	Active  *plane.ReservationReply `json:"active,omitempty"`
}

func nativePairRestartStatus(t *testing.T, handler http.Handler, directory, secret string) nativePairRestartReceipts {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	defer server.Close()

	var handoff coordinationMessageExchange
	nativePairReadEvidence(t, directory, "handoff-wire.json", &handoff)
	handoff.Operation = "status"
	var receipts nativePairRestartReceipts
	nativePairStatus(t, server, coordinationMessagesPath, handoff.Envelope.To.Node, handoff.Envelope.To.Owner, secret, handoff, &receipts.Handoff)
	if !receipts.Handoff.Valid(handoff.Envelope) || receipts.Handoff.State != "completed" {
		t.Fatalf("completed handoff receipt unavailable (state %q)", receipts.Handoff.State)
	}

	readReservation := func(filename, status string, current bool) plane.ReservationReply {
		var input reservationExchange
		nativePairReadEvidence(t, directory, filename, &input)
		input.Operation = "status"
		var reply plane.ReservationReply
		nativePairStatus(t, server, coordinationReservationsPath, input.Envelope.Node, input.Envelope.Owner, secret, input, &reply)
		if !reply.Valid(input.Envelope) || reply.Current != current || reply.Result == nil || reply.Result.Status != status {
			t.Fatalf("%s did not return a valid %s result with current=%v", filename, status, current)
		}
		// Authority time is a new observation on each request.
		reply.Now = time.Time{}
		return reply
	}
	receipts.Reserve = readReservation("reserve-wire.json", "reserved", false)
	receipts.Release = readReservation("release-wire.json", "released", false)
	if os.Getenv("WEBMUX_NATIVE_PAIR_ACTIVE_RESTART") == "1" {
		active := readReservation("active-reserve-wire.json", "reserved", true)
		if active.Result.Fence <= receipts.Release.Result.Fence || active.Epoch != receipts.Release.Epoch {
			t.Fatal("active worker lease did not advance the released fence in the same authority epoch")
		}
		receipts.Active = &active
	}
	if receipts.Reserve.Result.Record != receipts.Release.Result.Record || receipts.Reserve.Result.Fence != receipts.Release.Result.Fence {
		t.Fatal("release did not retire the original worker lease")
	}
	return receipts
}

func verifyNativePairHandoffRestart(t *testing.T, s *Server, directory, secret string) {
	t.Helper()
	receipts := nativePairRestartStatus(t, s.Handler(), directory, secret)
	nativePairWrite(t, filepath.Join(directory, "handoff-before-restart.json"), receipts.Handoff)
	nativePairWrite(t, filepath.Join(directory, "reservation-before-restart.json"), receipts)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestCoordinationNativePairRestartReadback$", "-test.v")
	child.Env = append(os.Environ(),
		"WEBMUX_PAIR_READBACK_STORE="+s.store.Home,
		"WEBMUX_PAIR_READBACK_DEFAULTS="+t.TempDir())
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("native handoff readback process failed: %v\n%s", err, output)
	}
}

func TestCoordinationNativePairRestartReadback(t *testing.T) {
	home, defaults := os.Getenv("WEBMUX_PAIR_READBACK_STORE"), os.Getenv("WEBMUX_PAIR_READBACK_DEFAULTS")
	if home == "" && defaults == "" {
		t.Skip("child process for explicit native handoff qualification")
	}
	directory := os.Getenv("WEBMUX_NATIVE_PAIR_DIR")
	if !filepath.IsAbs(home) || !filepath.IsAbs(defaults) || !filepath.IsAbs(directory) || os.Getenv("WEBMUX_NATIVE_PAIR_ROLE") != "verifier" {
		t.Fatal("expected private native pair paths and verifier role")
	}
	store, err := storage.Open(home, defaults)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(store, Options{Name: "native-pair-readback"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var previous nativePairRestartReceipts
	nativePairReadEvidence(t, directory, "reservation-before-restart.json", &previous)
	got := nativePairRestartStatus(t, s.Handler(), directory, nodeNetworkSecret(t, directory))
	if !reflect.DeepEqual(got, previous) {
		t.Fatal("receiver restart changed the completed handoff or historical worker lease")
	}
	nativePairWrite(t, filepath.Join(directory, "handoff-after-restart.json"), got.Handoff)
	nativePairWrite(t, filepath.Join(directory, "reservation-after-restart.json"), got)
}
