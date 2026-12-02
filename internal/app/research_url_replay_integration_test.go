package app_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/agent"
	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/huangxinxinyu/nano-notebook/internal/promptcatalog"
)

// From research.executor@48 root's first repeat of a read_url it already read
// returns the stored page instead of a duplicate error; a failed URL and a
// third identical call keep the error, and older Definitions are unchanged.
func TestResearchV48ReplaysTheFirstRepeatedURLRead(t *testing.T) {
	api := newTestAPI(t)
	ctx := context.Background()
	root, _, _, _ := admitResearchExecutionForRelease(t, api, "url-replay@example.com", "nano.default@63")
	runtime, err := agent.NewResearchRuntime(api.db.Pool(), promptcatalog.MustLoadEmbedded())
	if err != nil {
		t.Fatal(err)
	}
	attempt := attemptFromClaim(root)
	execution, err := runtime.Load(ctx, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if execution.AgentConfigID != "research.executor@48" {
		t.Fatalf("definition=%s", execution.AgentConfigID)
	}
	ran := 0
	guarded := agent.NewResearchReplayingAction(api.db.Pool(), countingAction{name: "read_url", ran: &ran})
	page := json.RawMessage(`{"title":"A","final_url":"https://example.com/a","markdown":"the stored page text","engine":"test","word_count":4,"truncated":false}`)
	readA := json.RawMessage(`{"url":"https://example.com/a"}`)
	readB := json.RawMessage(`{"url":"https://example.com/b"}`)
	appendResearchProposal(t, runtime, attempt, 1, []models.ActionProposal{{Name: "read_url", Input: readA}, {Name: "read_url", Input: readB}})
	appendResearchResult(t, runtime, attempt, 1, 0, agent.ActionResult{Status: agent.ActionSucceeded, Output: page})
	appendResearchResult(t, runtime, attempt, 1, 1, agent.ActionResult{Status: agent.ActionDomainError, ErrorCode: "read_url_unavailable"})

	execute := func(decision int, input json.RawMessage, definition string) agent.ActionResult {
		t.Helper()
		result, err := guarded.Execute(ctx, agent.ActionRequest{
			ActionID: "decision:" + strconv.Itoa(decision) + "/action:0", Input: input, Attempt: attempt,
			Definition: agentcatalog.MustParseReference(definition),
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	appendResearchProposal(t, runtime, attempt, 2, []models.ActionProposal{{Name: "read_url", Input: readA}})
	replayed := execute(2, readA, "research.executor@48")
	if replayed.Status != agent.ActionSucceeded || !strings.Contains(string(replayed.Output), "the stored page text") ||
		!strings.Contains(string(replayed.Output), `"note":"Already read as decision:1/action:0`) || ran != 0 {
		t.Fatalf("replayed=%+v output=%s ran=%d", replayed, replayed.Output, ran)
	}
	if legacy := execute(2, readA, "research.executor@47"); legacy.Error == nil || legacy.Error.Code != "research_duplicate_action" {
		t.Fatalf("v47 repeat=%+v", legacy)
	}
	appendResearchResult(t, runtime, attempt, 2, 0, replayed)

	appendResearchProposal(t, runtime, attempt, 3, []models.ActionProposal{{Name: "read_url", Input: readA}})
	third := execute(3, readA, "research.executor@48")
	if third.Error == nil || third.Error.Code != "research_duplicate_action" {
		t.Fatalf("third read=%+v", third)
	}
	appendResearchResult(t, runtime, attempt, 3, 0, third)
	appendResearchProposal(t, runtime, attempt, 4, []models.ActionProposal{{Name: "read_url", Input: readB}})
	if failed := execute(4, readB, "research.executor@48"); failed.Error == nil || failed.Error.Code != "research_duplicate_action" || ran != 0 {
		t.Fatalf("failed URL repeat=%+v ran=%d", failed, ran)
	}
}
