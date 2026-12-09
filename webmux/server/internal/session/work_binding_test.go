package session

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestBoundWorkSourceRequiresFreshSignedRegistrationAndLiveRecheck(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("binding credentials unqualified on this platform")
	}
	for _, boundary := range []string{"valid", "different-focus", "strong-needs-binding", "missing-candidate", "missing-binder", "invalid-candidate", "unsigned-source", "wrong-signature", "wrong-public-key", "wrong-invocation", "wrong-thread", "source-exited", "replayed-liveness", "changed-public-key", "changed-directory", "changed-version", "changed-provider", "changed-key", "cancelled"} {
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
			invocation, candidate := strings.Repeat("b", 32), "01a24ecc-be05-74c1-b931-c1acf3f3de6e"
			file, pub, cleanup, err := workerbinding.New(invocation)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			directory := t.TempDir()
			var reads, binds atomic.Int32
			p.observe = func(_ context.Context, q recovery.RPCRequest) recovery.RPCResponse {
				n := reads.Add(1)
				if q.Operation != "work-source" || q.WorkerInstance != invocation || q.TaskEvidence || q.Action != nil || q.Recording != nil {
					t.Fatal("binding changed provider policy or task")
				}
				if _, e := b.Get("owner", original.ID); e != nil {
					t.Fatal("source RPC held broker lock", e)
				}
				frame := recovery.WorkSourceSnapshot{MCPPublicKey: pub, Instance: invocation, Nonce: fmt.Sprintf("%032x", n), CLI: "codex", Version: "codex-cli 0.174.0", NativeEvidence: "unavailable", Directory: directory, Platform: runtime.GOOS, ObservedAt: time.Now().UTC()}
				if boundary == "different-focus" {
					frame.NativeEvidence = "native-selection"
					frame.NativeSession = "01a24ecc-bfed-7e83-9709-64cb8b1e2c87"
				}
				if boundary == "strong-needs-binding" {
					frame.NativeEvidence = "native-selection"
					frame.NativeSession = candidate
				}
				if n > 1 {
					switch boundary {
					case "source-exited":
						return recovery.RPCResponse{Error: "source closed"}
					case "replayed-liveness":
						frame.Nonce = fmt.Sprintf("%032x", 1)
					case "changed-public-key":
						frame.MCPPublicKey = strings.Repeat("0", 64)
					case "changed-directory":
						frame.Directory = directory + "-other"
					case "changed-version":
						frame.Version = "codex-cli 0.171.0"
					}
				}
				raw, _ := json.Marshal(frame)
				mac := hmac.New(sha256.New, []byte(key))
				mac.Write(raw)
				frame.MAC = hex.EncodeToString(mac.Sum(nil))
				if boundary == "unsigned-source" {
					frame.MAC = ""
				}
				return recovery.RPCResponse{Protocol: 1, WorkSource: &frame}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			binder := WorkSourceBinder(func(ctx context.Context, observed recovery.WorkSourceSnapshot, nonce string) (workerbinding.Proof, error) {
				binds.Add(1)
				if _, e := b.Get("owner", original.ID); e != nil {
					t.Fatal("native challenge held broker lock", e)
				}
				if observed.MCPPublicKey != pub || observed.Instance != invocation || !workerbinding.ValidNonce(nonce) {
					t.Fatal("untrusted source reached native adapter")
				}
				proof, e := workerbinding.Sign(file, invocation, nonce, candidate, workerbinding.CodexVersion)
				if e != nil {
					return proof, e
				}
				switch boundary {
				case "wrong-signature":
					proof.Signature = strings.Repeat("0", 128)
				case "wrong-public-key":
					other, _, end, e := workerbinding.New(invocation)
					if e != nil {
						t.Fatal(e)
					}
					defer end()
					proof, e = workerbinding.Sign(other, invocation, nonce, candidate, workerbinding.CodexVersion)
					if e != nil {
						t.Fatal(e)
					}
				case "wrong-invocation":
					proof.Invocation = strings.Repeat("c", 32)
				case "wrong-thread":
					proof.Thread = "01a24ecc-bfed-7e83-9709-64cb8b1e2c87"
				case "changed-provider":
					b.mu.Lock()
					entry.generation++
					b.mu.Unlock()
				case "changed-key":
					b.mu.Lock()
					entry.value.RecoveryKey = strings.Repeat("c", 32)
					b.mu.Unlock()
				case "cancelled":
					cancel()
				}
				return proof, nil
			})
			hint := candidate
			switch boundary {
			case "missing-candidate", "strong-needs-binding":
				hint = ""
			case "missing-binder":
				binder = nil
			case "invalid-candidate":
				hint = "untrusted-garbage"
			}
			source, err := b.ObserveBoundWorkSource(ctx, "owner", original.ID, invocation, hint, binder)
			if boundary == "valid" || boundary == "different-focus" {
				if err != nil || source.NativeSession != candidate || source.Invocation != invocation || reads.Load() != 2 || binds.Load() != 1 {
					t.Fatal("signed live binding refused", source, err)
				}
				current, _ := b.Get("owner", original.ID)
				if current.Recovery != nil {
					t.Fatal("MCP conversation proof became a recovery selection")
				}
			} else if err == nil {
				t.Fatal("invalid source binding admitted", boundary)
			}
			if boundary == "unsigned-source" && binds.Load() != 0 {
				t.Fatal("unauthenticated public key reached native adapter")
			}
		})
	}
}
