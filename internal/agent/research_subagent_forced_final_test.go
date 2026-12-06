package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/models"
)

func readerExecution(executor string) Execution {
	return Execution{AgentConfigID: executor, ParentRunID: "run_root", SubagentTask: researchReaderTaskPrefix + " https://example.com/a.pdf"}
}

func TestReaderWithToolsClosedMayReturnFinalWithoutCardsFromExecutor52(t *testing.T) {
	runtime := &ResearchRuntime{}
	final := models.ModelDecision{Final: &models.FinalDraft{Text: "The PDF failed to import; nothing was read."}}
	for _, test := range []struct {
		executor    string
		toolsClosed bool
		accepted    bool
	}{
		{"research.executor@52", true, true},
		{"research.executor@52", false, false},
		{"research.executor@49", true, false},
	} {
		execution := readerExecution(test.executor)
		execution.ToolsClosed = test.toolsClosed
		_, err := runtime.PrepareDecisionResponse(context.Background(), execution, CheckpointPrefix{}, final)
		if (err == nil) != test.accepted {
			t.Fatalf("%s toolsClosed=%v err=%v", test.executor, test.toolsClosed, err)
		}
	}
}

func TestReservedFinalFallbackNamesTheSubagentsCardsFromExecutor52(t *testing.T) {
	runtime := &ResearchRuntime{}
	card := func(id string) AcceptedAction {
		output, _ := json.Marshal(recordClaimOutput{ID: id, Status: "verified"})
		return AcceptedAction{Name: recordClaimActionName, Result: &ActionResult{Status: ActionSucceeded, Output: output}}
	}
	prefix := CheckpointPrefix{Proposals: []AcceptedProposal{{Actions: []AcceptedAction{card("c12"), {Name: "read_url"}}}, {Actions: []AcceptedAction{card("c13")}}}}
	final, ok, err := runtime.ReservedFinalFallback(context.Background(), readerExecution("research.executor@52"), prefix)
	if err != nil || !ok || !strings.Contains(final.Text, "2 claim cards: c12, c13") || !strings.Contains(final.Text, "unfinished") {
		t.Fatalf("final=%q ok=%v err=%v", final.Text, ok, err)
	}
	if final, ok, _ := runtime.ReservedFinalFallback(context.Background(), readerExecution("research.executor@52"), CheckpointPrefix{}); !ok || !strings.Contains(final.Text, "no claim cards") {
		t.Fatalf("final=%q ok=%v", final.Text, ok)
	}
	for _, execution := range []Execution{readerExecution("research.executor@49"), {AgentConfigID: "research.executor@52"}} {
		if _, ok, _ := runtime.ReservedFinalFallback(context.Background(), execution, prefix); ok {
			t.Fatalf("fallback for %+v", execution)
		}
	}
}

func TestSubagentThatNeverActedGetsARuntimeFinalFromExecutor54(t *testing.T) {
	runtime := &ResearchRuntime{}
	// Taken from DRB task 59: a reader started after the tree budget was
	// spent wrote its first tool call as text and returned it as Final.
	fake := models.ModelDecision{Final: &models.FinalDraft{Text: "Let me start by reading the URL.\n\n<read_url>\n<url>https://example.com/a</url>\n</read_url>"}}
	execution := readerExecution("research.executor@54")
	execution.ToolsClosed = true
	decision, err := runtime.PrepareDecisionResponse(context.Background(), execution, CheckpointPrefix{}, fake)
	if err != nil || decision.Final == nil || decision.Final.Text != subagentStarvedFinal {
		t.Fatalf("decision=%+v err=%v", decision, err)
	}
	acted := CheckpointPrefix{Proposals: []AcceptedProposal{{Actions: []AcceptedAction{{Name: "read_url"}}}}}
	for _, test := range []struct {
		executor    string
		toolsClosed bool
		prefix      CheckpointPrefix
	}{
		{"research.executor@54", true, acted},
		{"research.executor@54", false, CheckpointPrefix{}},
		{"research.executor@53", true, CheckpointPrefix{}},
	} {
		execution := readerExecution(test.executor)
		execution.ToolsClosed = test.toolsClosed
		decision, _ := runtime.PrepareDecisionResponse(context.Background(), execution, test.prefix, fake)
		if decision.Final != nil && decision.Final.Text == subagentStarvedFinal {
			t.Fatalf("%s toolsClosed=%v replaced the Final", test.executor, test.toolsClosed)
		}
	}
}
