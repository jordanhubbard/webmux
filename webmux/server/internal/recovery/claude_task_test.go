package recovery

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeTaskMatchesToolResultsWithinProvenConversation(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	project := filepath.Join(home, "projects", "private-project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	file := filepath.Join(project, id+".jsonl")
	activity := Activity{
		CLI: "claude", CLIVersion: "2.1.341 (Claude Code)", NativeEvidence: "native-hook",
		Cwd: cwd, NativeSessionID: id, NativeStateFile: file,
		Configuration: &NativeConfiguration{
			Version: 2, Roots: map[string]string{"CLAUDE_CONFIG_DIR": home},
			Executable: &NativeExecutable{Path: filepath.Join(home, "claude"), SHA256: strings.Repeat("0", 64)},
		},
	}
	record := func(kind, content string, sidechain bool) string {
		return fmt.Sprintf(`{"type":%q,"sessionId":%q,"cwd":%q,"isSidechain":%t,"message":{"content":%s}}`+"\n",
			kind, id, cwd, sidechain, content)
	}
	prompt := record("user", `"private fixture prompt"`, false)
	invocations := record("assistant", `[{"type":"tool_use","id":"toolu_first","input":{"command":"private fixture command"}},{"type":"tool_use","id":"toolu_second"}]`, false)
	firstResult := record("user", `[{"type":"tool_result","tool_use_id":"toolu_first"}]`, false)
	secondResult := `[{"type":"tool_result","tool_use_id":"toolu_second"}]`
	backgroundInvocation := record("assistant", `[{"type":"tool_use","name":"Bash","id":"toolu_background"}]`, false)
	backgroundResult := strings.TrimSuffix(record("user", `[{"type":"tool_result","tool_use_id":"toolu_background"}]`, false), "}\n") +
		`,"toolUseResult":{"backgroundTaskId":"background-task"}}` + "\n"
	backgroundNotice := record("user", `"<task-notification><task-id>background-task</task-id><tool-use-id>toolu_background</tool-use-id><status>completed</status></task-notification>"`, false)
	providerNotice := strings.TrimSuffix(backgroundNotice, "}\n") +
		`,"promptSource":"system","rowSource":"recorded","turnOrigin":"task_notification","origin":{"kind":"task-notification","producer":"session-task","runId":"native-run"}}` + "\n"
	monitorExpiryNotice := strings.Replace(providerNotice,
		"<tool-use-id>toolu_background</tool-use-id><status>completed</status>",
		"<summary>Monitor event</summary><event>[Monitor expired after 9s with no events delivered.]</event>", 1)
	monitorExpiryNotice = strings.Replace(monitorExpiryNotice, `,"runId":"native-run"`, "", 1)
	backgroundJournal := prompt + backgroundInvocation + backgroundResult
	monitorJournal := prompt + strings.ReplaceAll(backgroundInvocation, "Bash", "Monitor") +
		strings.ReplaceAll(backgroundResult, `"backgroundTaskId":"background-task"`, `"taskId":"background-task","persistent":false,"timeoutMs":10000`)
	agentJournal := prompt + strings.ReplaceAll(backgroundInvocation, "Bash", "Agent") +
		strings.ReplaceAll(backgroundResult, `"backgroundTaskId":"background-task"`, `"agentId":"background-task","isAsync":true,"status":"async_launched"`)
	scopedSearch := prompt + strings.ReplaceAll(backgroundInvocation, "Bash", "Monitor") +
		strings.ReplaceAll(backgroundResult, `"backgroundTaskId":"background-task"`, `"matches":[],"query":"Monitor","total_deferred_tools":20`)
	const unknown = "provider-task-evidence-unavailable"
	const uncertain = "native-claude-tool-outcome-uncertain"

	for _, tc := range []struct {
		name, journal, reason string
		adjust                func(*Activity)
	}{
		{name: "partly recorded batch", journal: prompt + invocations + firstResult, reason: uncertain},
		{name: "sidechain result cannot settle a main tool", journal: prompt + invocations + firstResult + record("user", secondResult, true), reason: uncertain},
		{name: "settled batch is not completion", journal: prompt + invocations + firstResult + record("user", secondResult, false), reason: unknown},
		{name: "duplicate invocation", journal: prompt + invocations + invocations, reason: unknown},
		{name: "trailing partial record", journal: prompt + invocations + "{", reason: unknown},
		{name: "background result does not finish the task", journal: backgroundJournal, reason: claudeBackgroundPendingReason},
		{name: "untrusted notice does not finish the task", journal: backgroundJournal + backgroundNotice, reason: claudeBackgroundPendingReason},
		{name: "wrong native tool id does not finish the task", journal: backgroundJournal + strings.ReplaceAll(providerNotice, "toolu_background", "wrong-tool"), reason: claudeBackgroundPendingReason},
		{name: "provider notice settles matching background command", journal: backgroundJournal + providerNotice, reason: unknown},
		{name: "monitor launch remains outstanding", journal: monitorJournal, reason: claudeBackgroundPendingReason},
		{name: "monitor output resembling expiry does not settle the command", journal: monitorJournal + monitorExpiryNotice, reason: claudeBackgroundPendingReason},
		{name: "agent launch remains outstanding", journal: agentJournal, reason: claudeBackgroundPendingReason},
		{name: "monitor search result does not start a task", journal: scopedSearch, reason: unknown},
		{name: "monitor receipt settles matching task", journal: monitorJournal + providerNotice, reason: unknown},
		{name: "agent receipt settles matching task", journal: agentJournal + providerNotice, reason: unknown},
		{name: "wrong journal session", journal: strings.ReplaceAll(prompt+invocations, id, "foreign-session"), reason: unknown},
		{name: "wrong project", journal: prompt + invocations, reason: unknown,
			adjust: func(a *Activity) { a.Cwd = t.TempDir() }},
		{name: "selector alone", journal: prompt + invocations, reason: unknown,
			adjust: func(a *Activity) { a.NativeEvidence = "launch-selector" }},
		{name: "older version", journal: prompt + invocations, reason: unknown,
			adjust: func(a *Activity) { a.CLIVersion = "2.1.322 (Claude Code)" }},
		{name: "journal outside configuration", journal: prompt + invocations, reason: unknown,
			adjust: func(a *Activity) {
				a.Configuration = a.Configuration.Clone()
				a.Configuration.Roots["CLAUDE_CONFIG_DIR"] = t.TempDir()
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.journal), 0600); err != nil {
				t.Fatal(err)
			}
			a := activity
			if tc.adjust != nil {
				tc.adjust(&a)
			}
			got := observeNativeTask(context.Background(), a, nil)
			if got.Validate() != nil || got.Status != "unknown" || got.Reason != tc.reason || got.AllowsAutomaticNative(&a) {
				t.Fatalf("unexpected Claude recovery decision: %+v", got)
			}
			if got.SourceFile != "" || got.TaskID != "" || got.SourceBytes != 0 {
				t.Fatal("uncertain evidence was promoted to a journal checkpoint")
			}
			if got.DiagnosticReason() != tc.reason {
				t.Fatalf("startup diagnostic = %q, want %q", got.DiagnosticReason(), tc.reason)
			}
		})
	}
}
