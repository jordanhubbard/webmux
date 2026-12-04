package session

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tuios.dev/progstatus"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func newTracker() (*programStatusTracker, *time.Time) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t := &programStatusTracker{}
	t.now = func() time.Time { return now }
	return t, &now
}

func TestProgramStatusTerminatorsAndFields(t *testing.T) {
	tr, _ := newTracker()
	v, _ := tr.Feed("hello \x1b]7501;state=working:progress=42:app=rex:title=" + b64("Build") + ":msg=" + b64("compiling") + "\a tail")
	if v == nil || v.State != "working" || v.Progress == nil || *v.Progress != 42 || v.App != "rex" || v.Title != "Build" || v.Message != "compiling" || v.Source != "reported" || v.Records != 1 || v.Stale {
		t.Fatalf("view %+v", v)
	}
	v, _ = tr.Feed("\x1b]7501;state=blocked:kind=permission\x1b\\")
	if v == nil || v.State != "blocked" || v.Kind != "permission" || v.Progress != nil {
		t.Fatalf("ST view %+v", v)
	}
	// Root view is the highest-urgency record.
	v, _ = tr.Feed("\x1b]7501;state=done:id=job/1\a")
	if v.State != "blocked" || v.Records != 2 {
		t.Fatalf("urgency %+v", v)
	}
}

func TestProgramStatusSplitAcrossChunks(t *testing.T) {
	seq := "x\x1b]7501;state=working:progress=7:app=rex\x1b\\y"
	for cut := 1; cut < len(seq); cut++ {
		tr, _ := newTracker()
		a, _ := tr.Feed(seq[:cut])
		b, _ := tr.Feed(seq[cut:])
		v := a
		if v == nil {
			v = b
		}
		if v == nil || v.State != "working" || *v.Progress != 7 {
			t.Fatalf("cut %d: %+v", cut, v)
		}
	}
	tr, _ := newTracker()
	var v *ProgramStatusView
	for i := 0; i < len(seq); i++ {
		if got, _ := tr.Feed(seq[i : i+1]); got != nil {
			v = got
		}
	}
	if v == nil || v.State != "working" {
		t.Fatal("byte-wise feed lost the sequence")
	}
}

func TestProgramStatusRejectsInvalidAndOversized(t *testing.T) {
	tr, _ := newTracker()
	for _, in := range []string{
		"\x1b]7501;state=bogus\a",
		"\x1b]7501;progress=5\a",
		"\x1b]7501;state=working:id=bad id\a",
		"\x1b]7501;state=working:title=" + strings.Repeat("A", 300) + "\a",
		"\x1b]7501;state=working:msg=" + b64("bad\x01control") + "\a",
		"\x1b]7501;?\a",
		"\x1b]7500;state=working\a",
		"\x1b]7501;state=working\x18\a",
	} {
		if v, c := tr.Feed(in); v != nil || c {
			t.Fatalf("accepted %q", in)
		}
	}
	// Oversized: the buffer stays bounded and the stream resyncs afterwards.
	big := "\x1b]7501;state=working:app=" + strings.Repeat("a", progstatus.MaxSequence+100) + "\a"
	if v, _ := tr.Feed(big); v != nil {
		t.Fatal("oversized sequence accepted")
	}
	if cap(tr.body) > 2*progstatus.MaxSequence {
		t.Fatalf("buffer grew to %d", cap(tr.body))
	}
	if v, _ := tr.Feed("\x1b]7501;state=idle\a"); v == nil || v.State != "idle" {
		t.Fatal("no resync after overflow")
	}
}

func TestProgramStatusRateLimit(t *testing.T) {
	tr, now := newTracker()
	applied := 0
	for i := 0; i < 100; i++ {
		if v, _ := tr.Feed("\x1b]7501;state=working:progress=" + string(rune('0'+i%10)) + "\a"); v != nil {
			applied++
		}
	}
	if applied != programStatusRate {
		t.Fatalf("applied %d in one instant, want %d", applied, programStatusRate)
	}
	*now = now.Add(time.Second)
	if v, _ := tr.Feed("\x1b]7501;state=idle\a"); v == nil {
		t.Fatal("tokens did not refill")
	}
}

func TestProgramStatusClear(t *testing.T) {
	tr, _ := newTracker()
	tr.Feed("\x1b]7501;state=working:id=a\a")
	tr.Feed("\x1b]7501;state=working:id=b\a")
	if v, c := tr.Feed("\x1b]7501;state=clear:id=a\a"); v == nil || c || v.Records != 1 {
		t.Fatalf("partial clear %+v %v", v, c)
	}
	if v, c := tr.Feed("\x1b]7501;state=clear\a"); v != nil || !c {
		t.Fatalf("clear %+v %v", v, c)
	}
}

func TestProgramStatusStaleIsComputedOnRead(t *testing.T) {
	old := time.Now().Add(-ProgramStatusStaleAfter - time.Minute).UTC().Format(time.RFC3339Nano)
	for state, want := range map[string]bool{"working": true, "blocked": true, "done": false, "idle": false, "error": false} {
		v := (&ProgramStatusView{State: state, UpdatedAt: old, Source: "reported"}).clone(time.Now())
		if v.Stale != want {
			t.Fatalf("%s stale=%v", state, v.Stale)
		}
	}
	fresh := (&ProgramStatusView{State: "working", UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}).clone(time.Now())
	if fresh.Stale {
		t.Fatal("fresh status is stale")
	}
	p := 5
	orig := &ProgramStatusView{State: "working", Progress: &p, UpdatedAt: old}
	c := orig.clone(time.Now())
	*c.Progress = 9
	if *orig.Progress != 5 || orig.Stale {
		t.Fatal("clone aliases or mutates original")
	}
}

func TestBrokerProgramStatusEventsListAndReset(t *testing.T) {
	b, store, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	other := create(t, b, "stranger")
	<-launched
	v, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	seq := "\x1b]7501;state=blocked:kind=question:app=rex:title=" + b64("<b>t</b>") + "\x1b\\"
	p.output(t, seq[:11])
	p.output(t, seq[11:]+"after\n")
	var status, output string
	for status == "" || !strings.Contains(output, seq) {
		select {
		case <-v.Ready():
			e := v.Take()
			switch e["type"] {
			case "program_status":
				status = e["state"].(string)
				if e["session_id"] != s.ID || e["source"] != "reported" || e["title"] != "<b>t</b>" || e["kind"] != "question" || e["stale"] != false || e["records"] != 1 {
					t.Fatalf("event %v", e)
				}
			case "output":
				output += e["data"].(string)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("status=%q output=%q", status, output)
		}
	}
	// The raw sequence reaches viewers and scrollback unchanged.
	if text, _ := b.Scrollback("owner", s.ID); !strings.Contains(text, seq) {
		t.Fatal("sequence stripped from scrollback")
	}
	got, _ := b.Get("owner", s.ID)
	raw, _ := json.Marshal(got)
	var shape map[string]any
	_ = json.Unmarshal(raw, &shape)
	ps, _ := shape["program_status"].(map[string]any)
	if ps["state"] != "blocked" || ps["kind"] != "question" || ps["app"] != "rex" || ps["source"] != "reported" || ps["stale"] != false || ps["records"] != float64(1) || ps["updated_at"] == "" {
		t.Fatalf("session JSON %s", raw)
	}
	listed := false
	for _, item := range b.List("owner") {
		listed = listed || item.ID == s.ID && item.ProgramStatus != nil
	}
	if !listed {
		t.Fatal("list omits status")
	}
	if o, _ := b.Get("stranger", other.ID); o.ProgramStatus != nil {
		t.Fatal("status leaked to another session")
	}
	if len(b.List("stranger")) != 1 || b.List("stranger")[0].ProgramStatus != nil {
		t.Fatal("status leaked to another owner's list")
	}
	if _, err := b.Get("stranger", s.ID); err == nil {
		t.Fatal("cross-owner access")
	}
	if data, err := os.ReadFile(filepath.Join(store.Home, "data/sessions/sessions.yaml")); err == nil && strings.Contains(string(data), "program_status") {
		t.Fatal("status persisted")
	}
	// Process exit resets the status and tells viewers.
	p.exit()
	for {
		select {
		case <-v.Ready():
			if e := v.Take(); e["type"] == "program_status" && e["cleared"] == true {
				if after, _ := b.Get("owner", s.ID); after.ProgramStatus != nil {
					t.Fatal("status survived exit")
				}
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no cleared event")
		}
	}
}
