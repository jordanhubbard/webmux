package browser

import (
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"testing"
	"time"
)

// firstNavigationFixtureAdmission is the Node fixture's own bounded view of
// browser admission. It separates TCP accept, parsed requests, and stdout hit
// delivery so a missing hit is not attributed to cancellation ordering (#715).
type firstNavigationFixtureAdmission struct {
	NowMs                     int64 `json:"nowMs"`
	Connections               int64 `json:"connections"`
	ConnectionsWithoutRequest int64 `json:"connectionsWithoutRequest"`
	FirstConnectionMs         int64 `json:"firstConnectionMs"`
	LastConnectionMs          int64 `json:"lastConnectionMs"`
	FirstPendingMs            int64 `json:"firstPendingMs"`
	Requests                  struct {
		Health    int64 `json:"health"`
		Admission int64 `json:"admission"`
		Check     int64 `json:"check"`
		Pending   int64 `json:"pending"`
		Other     int64 `json:"other"`
	} `json:"requests"`
	HitLinesWritten int64 `json:"hitLinesWritten"`
	HitLinesFlushed int64 `json:"hitLinesFlushed"`
	HitWriteErrors  int64 `json:"hitWriteErrors"`
}

// firstNavigationAdmissionRecord aligns harness milestones on the fixture
// clock: the before snapshot's nowMs plus the harness-measured offset.
type firstNavigationAdmissionRecord struct {
	Before                *firstNavigationFixtureAdmission `json:"before,omitempty"`
	After                 *firstNavigationFixtureAdmission `json:"after,omitempty"`
	NavigateIssuedAtMs    int64                            `json:"navigateIssuedAtFixtureMs"`
	HitWaitEndedAtMs      int64                            `json:"hitWaitEndedAtFixtureMs"`
	HarnessHitsAtDeadline int64                            `json:"harnessHitsAtWaitEnd"`
	QueryFailed           bool                             `json:"queryFailed,omitempty"`
	Phase                 string                           `json:"phase"`
}

// fixtureMs maps a harness instant onto the fixture clock; -1 when the
// before snapshot is unavailable.
func (r *firstNavigationAdmissionRecord) fixtureMs(snapshotAt time.Time) int64 {
	if r.Before == nil {
		return -1
	}
	return r.Before.NowMs + time.Since(snapshotAt).Milliseconds()
}

func (r *firstNavigationAdmissionRecord) measure(site string, harnessHits int64) {
	after, err := queryFirstNavigationFixtureAdmission(site)
	r.After = after
	r.QueryFailed = r.QueryFailed || err != nil
	r.Phase = classifyFirstNavigationAdmission(r.Before, after, harnessHits)
}

func queryFirstNavigationFixtureAdmission(site string) (*firstNavigationFixtureAdmission, error) {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Get(site + "/admission")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var value firstNavigationFixtureAdmission
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&value); err != nil {
		return nil, err
	}
	return &value, nil
}

// classifyFirstNavigationAdmission names the first admission stage that did
// not advance between the snapshots. The after query opens one connection of
// its own, which is excluded from the browser's share.
func classifyFirstNavigationAdmission(before, after *firstNavigationFixtureAdmission, harnessHits int64) string {
	if before == nil || after == nil {
		return "admission_query_failed"
	}
	connections := after.Connections - before.Connections - 1
	pending := after.Requests.Pending - before.Requests.Pending
	switch {
	case pending == 0 && connections <= 0:
		return "no_browser_connection"
	case pending == 0 && after.Requests.Other > before.Requests.Other:
		return "unexpected_request_path"
	case pending == 0:
		return "connection_without_request"
	case after.HitWriteErrors > before.HitWriteErrors:
		return "hit_write_failed"
	case after.HitLinesFlushed < after.HitLinesWritten:
		return "hit_not_flushed"
	case harnessHits < after.HitLinesFlushed:
		return "hit_flushed_not_scanned"
	}
	return "admitted"
}

func TestClassifyFirstNavigationAdmission(t *testing.T) {
	base := func() *firstNavigationFixtureAdmission {
		v := &firstNavigationFixtureAdmission{Connections: 2}
		v.Requests.Health, v.Requests.Admission = 1, 1
		return v
	}
	before := base()
	cases := []struct {
		name   string
		mutate func(*firstNavigationFixtureAdmission)
		hits   int64
		want   string
	}{
		{"none", func(v *firstNavigationFixtureAdmission) { v.Connections++ }, 0, "no_browser_connection"},
		{"idle", func(v *firstNavigationFixtureAdmission) { v.Connections += 2; v.ConnectionsWithoutRequest++ }, 0, "connection_without_request"},
		{"other", func(v *firstNavigationFixtureAdmission) { v.Connections += 2; v.Requests.Other++ }, 0, "unexpected_request_path"},
		{"write", func(v *firstNavigationFixtureAdmission) {
			v.Connections += 2
			v.Requests.Pending, v.HitLinesWritten, v.HitWriteErrors = 1, 1, 1
		}, 0, "hit_write_failed"},
		{"unflushed", func(v *firstNavigationFixtureAdmission) {
			v.Connections += 2
			v.Requests.Pending, v.HitLinesWritten = 1, 1
		}, 0, "hit_not_flushed"},
		{"unscanned", func(v *firstNavigationFixtureAdmission) {
			v.Connections += 2
			v.Requests.Pending, v.HitLinesWritten, v.HitLinesFlushed = 1, 1, 1
		}, 0, "hit_flushed_not_scanned"},
		{"admitted", func(v *firstNavigationFixtureAdmission) {
			v.Connections += 2
			v.Requests.Pending, v.HitLinesWritten, v.HitLinesFlushed = 1, 1, 1
		}, 1, "admitted"},
	}
	for _, c := range cases {
		after := base()
		c.mutate(after)
		if got := classifyFirstNavigationAdmission(before, after, c.hits); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	if classifyFirstNavigationAdmission(nil, before, 0) != "admission_query_failed" {
		t.Fatal("missing snapshot must not be classified")
	}
}

// The real Node fixture must report its own admission counters; this runs
// wherever Node is installed and needs no browser.
func TestFirstNavigationNodeFixtureAdmissionCounters(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is not installed")
	}
	site, hits := firstNavigationNodeFixture(t)
	before, err := queryFirstNavigationFixtureAdmission(site)
	if err != nil {
		t.Fatal(err)
	}
	if before.Requests.Health != 1 || before.Requests.Admission != 1 || before.Connections < 2 {
		t.Fatalf("fixture did not count harness admission: %+v", before)
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Get(site + "/check")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	after, err := queryFirstNavigationFixtureAdmission(site)
	if err != nil {
		t.Fatal(err)
	}
	if after.Requests.Check != 1 || after.HitLinesWritten != 1 || after.HitLinesFlushed != 1 || hits.Load() != 1 {
		t.Fatalf("fixture hit delivery not counted: %+v hits=%d", after, hits.Load())
	}
	if after.FirstConnectionMs < 0 || after.LastConnectionMs < after.FirstConnectionMs || after.NowMs < after.LastConnectionMs {
		t.Fatalf("fixture clock not monotonic: %+v", after)
	}
}
