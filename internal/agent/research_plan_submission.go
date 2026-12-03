package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
)

// submit_research_plan hands the Research plan over as tool arguments, which
// the provider returns as structured JSON, instead of as Final text that the
// planner may write as Markdown or wrap in leaked tool-call markup. From
// planner v21 the call ends the planning Run: PrepareDecisionResponse turns
// it into the plan Final before any checkpoint, so the Action itself never
// runs and no further model call is made.

const (
	submitResearchPlanActionName  = "submit_research_plan"
	researchPlanSubmissionVersion = 21
)

type submitResearchPlanAction struct{}

func NewSubmitResearchPlanAction() Action { return submitResearchPlanAction{} }

func (submitResearchPlanAction) CrashReplaySafe() bool { return true }

func (submitResearchPlanAction) Available(Execution) (bool, string) { return true, "" }

func (submitResearchPlanAction) Definition() models.ActionDefinition {
	return models.ActionDefinition{
		Name:        submitResearchPlanActionName,
		Description: "Submit the finished Research Plan to the Member. This ends planning: call it alone, once the plan is decision complete, and write no plan in message text.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["title","objective","scope","research_questions","investigation_tracks","source_strategy","analysis_method","deliverable_outline","completion_criteria"],"properties":{` +
			`"title":{"type":"string","minLength":1},` +
			`"objective":{"type":"string","minLength":1},` +
			`"scope":{"type":"string","minLength":1,"description":"In and out of scope, then one sentence starting with Prior:, then one sentence per assumption starting with Assumption:."},` +
			`"research_questions":{"type":"array","minItems":1,"items":{"type":"string","minLength":1},"description":"Each as Q<n>: <question> — Decides: <…> — Settled by: <…>."},` +
			`"investigation_tracks":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}},` +
			`"source_strategy":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}},` +
			`"analysis_method":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}},` +
			`"deliverable_outline":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}},` +
			`"completion_criteria":{"type":"array","minItems":1,"items":{"type":"string","minLength":1}}}}`),
	}
}

func (submitResearchPlanAction) ValidateInput(raw json.RawMessage) error {
	_, err := researchPlanFromSubmission(raw)
	return err
}

func (submitResearchPlanAction) Execute(context.Context, ActionRequest) (ActionResult, error) {
	return ActionResult{}, errors.New("submit_research_plan ends planning before it is executed")
}

// researchPlanFromSubmission builds the stored plan from the tool arguments.
// Fields the schema does not name are dropped rather than sent back, and the
// legacy clarifying_questions field is filled in empty.
func researchPlanFromSubmission(raw json.RawMessage) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("submit_research_plan arguments must be one JSON object; %v", err)
	}
	plan := make(map[string]json.RawMessage, len(object)+1)
	for _, key := range []string{"title", "objective", "scope", "research_questions", "investigation_tracks", "source_strategy", "analysis_method", "deliverable_outline", "completion_criteria"} {
		if value, ok := object[key]; ok {
			plan[key] = value
		}
	}
	plan["clarifying_questions"] = json.RawMessage(`[]`)
	encoded, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	return ValidateResearchPlanJSON(string(encoded))
}

func isResearchPlanSubmissionExecution(execution Execution) bool {
	reference, err := agentcatalog.ParseReference(execution.AgentConfigID)
	return err == nil && reference.Identity == "research.planner" && reference.Version >= researchPlanSubmissionVersion
}

// submittedResearchPlan returns the plan from the last submit_research_plan
// call in a proposal. Other calls in the same batch are dropped: the plan is
// done, so a search or question sent with it no longer matters.
func submittedResearchPlan(proposal *models.ActionProposalBatch) (json.RawMessage, bool, error) {
	if proposal == nil {
		return nil, false, nil
	}
	for index := len(proposal.Actions) - 1; index >= 0; index-- {
		if proposal.Actions[index].Name == submitResearchPlanActionName {
			plan, err := researchPlanFromSubmission(proposal.Actions[index].Input)
			return plan, true, err
		}
	}
	return nil, false, nil
}
