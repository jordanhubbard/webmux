package evaluator

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestResumeGoalIsDistinctFromAdviceAndBoundToTrustedObservation(t *testing.T) {
	for _, tc := range []struct {
		name, code     string
		advice, resume bool
		want           int
	}{{"paused-resume", "resume_goal", false, true, 1}, {"advice-cannot-resume", "resume_goal", true, false, 0}, {"paused-cannot-receive-advice", "event_wait", false, true, 0}, {"unauthorized-paused", "resume_goal", false, false, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			sends := 0
			e, err := New(t.TempDir(), "owner", Callbacks{
				Observe: func(context.Context) ([]Observation, error) {
					return []Observation{{ID: "codex:owned", Kind: "codex", Evidence: "existing paused goal", CanSteer: tc.advice, CanResumeGoal: tc.resume, ResumeGoalBinding: "server-native-binding"}}, nil
				},
				Complete: func(_ context.Context, system, data string, _ Settings) (string, error) {
					if !strings.Contains(system, "can_resume_goal=true") || strings.Contains(data, "server-native-binding") {
						t.Fatal("resume authority not isolated from model")
					}
					return `{"summary":"Existing paused goal","actions":[{"target":"codex:owned","intervention":"` + tc.code + `","reason":"The owner authorized resuming this paused goal."}]}`, nil
				},
				Steer: func(_ context.Context, o Observation, text, id string) (string, error) {
					sends++
					if o.Intervention != "resume_goal" || o.ResumeGoalBinding != "server-native-binding" || !strings.Contains(text, "Specific finding:") {
						t.Fatal("unbound resume")
					}
					return "acknowledged", nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			e.Tick(context.Background())
			if sends != tc.want {
				t.Fatal("incorrect lifecycle/advice dispatch", sends, tc.want)
			}
		})
	}
}

func TestNewPausedEpisodeDoesNotInheritHourLongAdviceCooldown(t *testing.T) {
	now := time.Now()
	binding := "goal-pause-one"
	evidence := "paused after turn one"
	sends := 0
	e, err := New(t.TempDir(), "owner", Callbacks{
		Observe: func(context.Context) ([]Observation, error) {
			return []Observation{{ID: "codex:owned", Kind: "codex", CanResumeGoal: true, ResumeGoalBinding: binding, Evidence: evidence}}, nil
		},
		Complete: func(context.Context, string, string, Settings) (string, error) {
			return `{"summary":"Paused goal","actions":[{"target":"codex:owned","intervention":"resume_goal","reason":"The existing goal is paused."}]}`, nil
		},
		Steer: func(context.Context, Observation, string, string) (string, error) {
			sends++
			return "acknowledged", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	now = now.Add(6 * time.Minute)
	evidence = "more context for same paused episode"
	e.Tick(context.Background())
	if sends != 1 {
		t.Fatal("same paused episode repeated")
	}
	now = now.Add(6 * time.Minute)
	binding = "goal-pause-two"
	evidence = "paused after a different native turn"
	e.Tick(context.Background())
	if sends != 2 {
		t.Fatal("new paused episode waited on advice cooldown", sends)
	}
}
