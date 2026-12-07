package session

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestWorkSourceRejectsStaleInvocationsAndReplacedProviders(t *testing.T) {
	for _, boundary := range []string{"valid", "wrong-invocation", "unsigned", "stale", "future", "unqualified", "new-provider", "new-key", "new-directory", "inactive", "cancelled"} {
		t.Run(boundary, func(t *testing.T) {
			b, _, _ := fixture(t)
			p := &coordinationObserveProcess{fakeProcess: fake()}
			b.launch = func(terminal.LaunchRequest, string) (process, error) { return p, nil }
			original, err := b.Create("owner", CreateRequest{Transport: "local"})
			if err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			entry := b.entries[original.ID]
			entry.value.State = "connected"
			entry.value.RecoveryKey = strings.Repeat("a", 32)
			key := entry.value.RecoveryKey
			oldValue, oldRun, oldGeneration := entry.value.clone(), entry.run, entry.generation
			b.mu.Unlock()
			defer func() {
				b.mu.Lock()
				entry.value, entry.run, entry.generation = oldValue, oldRun, oldGeneration
				b.mu.Unlock()
			}()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p.observe = func(_ context.Context, r recovery.RPCRequest) recovery.RPCResponse {
				if r.Operation != "work-source" || r.WorkerInstance != strings.Repeat("b", 32) || r.TaskEvidence || r.Action != nil || r.Recording != nil {
					t.Fatal("source probe carried task execution or recording mutation", r.Operation)
				}
				// A blocked provider call must never retain the broker lock.
				if _, err := b.Get("owner", original.ID); err != nil {
					t.Fatal(err)
				}
				frame := recovery.WorkSourceSnapshot{Instance: r.WorkerInstance, Nonce: strings.Repeat("c", 32), CLI: "codex", Version: "0.174.0", NativeSession: "6b06908a-83c3-4050-9e98-a83bbd412681", NativeEvidence: "native-selection", Directory: t.TempDir(), Platform: runtime.GOOS, ObservedAt: time.Now().UTC()}
				switch boundary {
				case "wrong-invocation":
					frame.Instance = strings.Repeat("d", 32)
				case "stale":
					frame.ObservedAt = time.Now().Add(-time.Minute)
				case "future":
					frame.ObservedAt = time.Now().Add(time.Minute)
				case "unqualified":
					frame.NativeEvidence = "launch-selector"
				case "cancelled":
					cancel()
				}
				raw, _ := json.Marshal(frame)
				mac := hmac.New(sha256.New, []byte(key))
				_, _ = mac.Write(raw)
				frame.MAC = hex.EncodeToString(mac.Sum(nil))
				if boundary == "unsigned" {
					frame.MAC = ""
				}
				b.mu.Lock()
				switch boundary {
				case "new-provider":
					entry.generation++
				case "new-key":
					entry.value.RecoveryKey = strings.Repeat("d", 32)
				case "new-directory":
					entry.value.CoordinationActivity = &CoordinationObservation{Directory: t.TempDir()}
				case "inactive":
					entry.value.State = "disconnected"
				}
				b.mu.Unlock()
				return recovery.RPCResponse{Protocol: 1, WorkSource: &frame}
			}
			source, err := b.ObserveWorkSource(ctx, "owner", original.ID, strings.Repeat("b", 32))
			if boundary == "valid" {
				if err != nil || len(source.Instance) != 64 || source.NativeSession == "" || source.BrokerRun == 0 {
					t.Fatal(source, err)
				}
			} else if err == nil {
				t.Fatal("stale or unqualified source accepted", boundary)
			}
		})
	}
}
