//go:build darwin || linux

package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func admitNativePeerFixture(t *testing.T, p *peerAdmissionHTTPFixture) plane.WorkAssignment {
	t.Helper()
	hardware := p.f.s.hardware.Sample(context.Background(), p.f.s.store.Home)
	if hardware.CPU.Utilization.Value == nil {
		time.Sleep(10100 * time.Millisecond)
		hardware = p.f.s.hardware.Sample(context.Background(), p.f.s.store.Home)
	}
	if !hardware.Fresh(time.Now()) || hardware.CPU.Utilization.Value == nil {
		t.Fatal("fresh fixture host metrics unavailable")
	}
	status, raw := p.call(peerWorkExchange{Operation: "admit", Envelope: p.envelope})
	if status != 200 {
		t.Fatal(status, string(raw))
	}
	a, err := p.f.s.sessionCoord.service.WorkAssignment(p.node, "owner", p.envelope.DestinationID())
	if err != nil || a.Native == nil || a.State != "admitted" {
		t.Fatal(a, err)
	}
	p.f.steerThreadID.Store(a.Native.Session)
	return a
}

func TestIncomingPeerNativeDeliveryPreservesRemoteAuthorityAndNeverReplays(t *testing.T) {
	for _, reason := range []string{"acknowledged", "lost-reply", "unloaded-readback", "revoked-during-proof", "changed-goal", "idle", "native-refusal"} {
		t.Run(reason, func(t *testing.T) {
			p := newPeerAdmissionHTTPFixture(t)
			f := p.f
			a := admitNativePeerFixture(t, p)
			before := f.s.sessions.List("owner")
			switch reason {
			case "lost-reply", "unloaded-readback":
				f.loseSteerReply.Store(true)
			case "revoked-during-proof":
				p.revoke.Store(true)
			case "changed-goal":
				f.taskGoalCreation.Store(200)
			case "idle":
				f.statusType.Store("idle")
			case "native-refusal":
				f.rejectSteer.Store(true)
			}
			f.s.maintainPeerWorkDeliveries(context.Background())
			if reason == "revoked-during-proof" || reason == "changed-goal" || reason == "idle" {
				f.queuedMu.Lock()
				count := len(f.steered)
				f.queuedMu.Unlock()
				if count != 0 {
					t.Fatal("changed admission guard still sent native work", reason, count)
				}
				f.taskGoalCreation.Store(100)
				f.statusType.Store("active")
				if reason == "revoked-during-proof" {
					requireStatus(t, request(f.handler, "PUT", "/api/server-grants/work-source", `{"owner":"owner","coordination_work":true}`, token(t, f.s, "owner")), 204)
				}
				f.s.maintainPeerWorkDeliveries(context.Background())
			}
			if reason == "lost-reply" || reason == "unloaded-readback" {
				current, err := f.s.sessionCoord.service.WorkAssignment(p.node, "owner", a.ID)
				if err != nil || current.DeliveryState != "uncertain" {
					t.Fatal("lost reply did not retain uncertainty", current, err)
				}
				if err = f.s.sessionCoord.service.Close(); err != nil {
					t.Fatal(err)
				}
				f.s.sessionCoord.service = plane.New(f.s.store.Home)
				f.s.sessionCoord.service.Policy = f.s.coordinatorEnabled
				if reason == "unloaded-readback" {
					f.statusType.Store("notLoaded")
				}
			}
			for i := 0; i < 2; i++ {
				f.s.maintainPeerWorkDeliveries(context.Background())
			}
			current, err := f.s.sessionCoord.service.WorkAssignment(p.node, "owner", a.ID)
			state := "acknowledged"
			expectedSends := 1
			if reason == "native-refusal" {
				state = "refused"
				expectedSends = 0
			}
			if err != nil || current.State != "admitted" || current.DeliveryState != state || current.DeliveryReceipt == "" {
				t.Fatal(reason, current, err)
			}
			f.queuedMu.Lock()
			sends := len(f.steered)
			f.queuedMu.Unlock()
			if sends != expectedSends || p.process.inputs.Load() != 0 {
				t.Fatal("native notice replayed or terminal input used", sends, p.process.inputs.Load())
			}
			for _, method := range f.methods() {
				if method == "turn/start" || method == "thread/goal/set" || method == "thread/resume" {
					t.Fatal("delivery replaced or resumed the original task", method)
				}
			}
			tasks, err := f.s.sessionCoord.service.TaskInventory(p.node, "owner", a.Project, "", 100)
			if err != nil || len(tasks.Tasks) != 0 || len(tasks.Authorities) != 1 || tasks.Authorities[0].Node != p.source {
				t.Fatal("delivery bypassed project authority", tasks, err)
			}
			status, raw := p.call(peerWorkExchange{Operation: "status", Envelope: p.envelope})
			var receipt plane.PeerWorkReceipt
			if status != 200 || json.Unmarshal(raw, &receipt) != nil || !receipt.Valid(p.envelope) || receipt.State != "admitted" || receipt.Delivery != state || receipt.ExecutionAdmission {
				t.Fatal(status, string(raw))
			}
			if len(f.s.sessions.List("owner")) != len(before) {
				t.Fatal("native work added a terminal")
			}
			original, err := f.s.sessions.Get("owner", p.original.ID)
			if err != nil || original.CreatedAt != p.original.CreatedAt || original.State != "connected" {
				t.Fatal("native work replaced original process", original, err)
			}
			engine, err := f.s.evaluatorFor("owner")
			if err != nil {
				t.Fatal(err)
			}
			visible := false
			for _, entry := range engine.View().Entries {
				if strings.HasPrefix(entry.Target, "work:incoming:") && entry.Kind == "work_notification_deferred" && entry.Receipt == "" {
					t.Fatal("deferred native delivery did not explain its reason")
				}
				if strings.HasPrefix(entry.Target, "work:incoming:") && strings.Contains(entry.Input, a.Spec.Scope) && strings.Contains(entry.Input, a.ID) {
					visible = true
					if strings.Count(entry.Input, "WebMux independent evaluator: ") != 1 {
						t.Fatal("native input prefix was duplicated")
					}
				}
			}
			if !visible {
				t.Fatal("native work intent missing from reviewer pane")
			}
		})
	}
}
