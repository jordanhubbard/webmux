package evaluator

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestGuidanceLoadsForReviewQuestionsAndRestoredWorker(t *testing.T) {
	now := time.Now()
	c := Configuration{Revision: "model-and-guide-r1", Configured: true, Guidance: "# Local skills\nResume the existing paused goal."}
	prompts := []string{}
	cb := Callbacks{Configuration: func(context.Context) (Configuration, error) { return c, nil }, Observe: func(context.Context) ([]Observation, error) {
		return []Observation{{ID: "job", Evidence: "same actual work"}}, nil
	}, Complete: func(_ context.Context, prompt, _ string, _ Settings) (string, error) {
		prompts = append(prompts, prompt)
		if strings.Contains(prompt, "NO action tools") {
			return "explanation", nil
		}
		return `{"summary":"observed","actions":[]}`, nil
	}}
	home := t.TempDir()
	e, err := New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	if len(prompts) != 1 || !strings.HasPrefix(prompts[0], Mission) || !strings.Contains(prompts[0], c.Guidance) {
		t.Fatal("startup review did not read skills", prompts)
	}
	e, err = New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	if err = e.Question(context.Background(), "Explain the current skills"); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 2 || !strings.Contains(prompts[1], c.Guidance) || !strings.Contains(prompts[1], "NO action tools") {
		t.Fatal("restored worker/question lost guidance or channel isolation")
	}
	calls := e.View().Calls
	c.Revision = "model-and-guide-r2"
	c.Guidance = "# Updated skills\nTrack the exact existing job."
	if err = e.RefreshConfiguration(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.View().Calls != calls {
		t.Fatal("editing guidance reset spent calls")
	}
	now = now.Add(6 * time.Minute)
	e.Tick(context.Background())
	if !strings.Contains(prompts[len(prompts)-1], c.Guidance) {
		t.Fatal("running reviewer did not reload skills")
	}
}

func TestGuidanceChangeDuringReviewPreventsSteering(t *testing.T) {
	c := Configuration{Revision: "before", Configured: true, Guidance: "old skills"}
	sends := 0
	cb := Callbacks{Configuration: func(context.Context) (Configuration, error) { return c, nil }, Observe: func(context.Context) ([]Observation, error) { return []Observation{{ID: "job", CanSteer: true}}, nil }, Complete: func(context.Context, string, string, Settings) (string, error) {
		c.Revision = "after"
		c.Guidance = "new skills"
		return `{"summary":"old decision","actions":[{"target":"job","intervention":"event_wait","reason":"old evidence"}]}`, nil
	}, Steer: func(context.Context, Observation, string, string) (string, error) { sends++; return "", nil }}
	e, err := New(t.TempDir(), "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	e.Tick(context.Background())
	if sends != 0 {
		t.Fatal("superseded guidance dispatched")
	}
	found := false
	for _, entry := range e.View().Entries {
		if entry.Kind == "configuration_changed" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing invalidated-decision explanation")
	}
}
