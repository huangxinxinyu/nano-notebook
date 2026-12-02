package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// researchDeduplicatingAction prevents a long Research Run from spending its
// external-call budget on an identical accepted tool input. The current
// proposal is already checkpointed when Execute runs, so two occurrences mean
// an earlier complete Agent Step used the same tool and canonical input.
type researchDeduplicatingAction struct {
	pool   *pgxpool.Pool
	action Action
	// replay serves the first repeat of a succeeded call from its checkpoint.
	replay bool
}

func NewResearchDeduplicatingAction(pool *pgxpool.Pool, action Action) Action {
	if pool == nil || action == nil {
		return action
	}
	return &researchDeduplicatingAction{pool: pool, action: action}
}

// NewResearchReplayingAction is NewResearchDeduplicatingAction that answers
// the first repeat of a succeeded call with the earlier call's stored Result
// instead of an error. Tool Result aging removes old page text from root's
// context, and root re-reads the URL rather than calling read_tool_result as
// the aged shell says; from research.executor@48 that re-read returns the
// stored page. The Result keeps the Tool's own output shape, so the Evidence
// Ledger, claim sources and capsules read it like the first one.
func NewResearchReplayingAction(pool *pgxpool.Pool, action Action) Action {
	if pool == nil || action == nil {
		return action
	}
	return &researchDeduplicatingAction{pool: pool, action: action, replay: true}
}

// researchRepeatReplayVersion is the first research.executor whose root gets
// the earlier result back on its first repeat of a read_url.
const researchRepeatReplayVersion = 48

func (a *researchDeduplicatingAction) Definition() models.ActionDefinition {
	return a.action.Definition()
}

func (a *researchDeduplicatingAction) ValidateInput(raw json.RawMessage) error {
	return a.action.ValidateInput(raw)
}

func (a *researchDeduplicatingAction) CrashReplaySafe() bool {
	policy, ok := a.action.(CrashReplayPolicy)
	return ok && policy.CrashReplaySafe()
}

func (a *researchDeduplicatingAction) CacheLongToolResults(definition agentcatalog.Reference) bool {
	policy, ok := a.action.(ToolResultCacheEligibility)
	return ok && policy.CacheLongToolResults(definition)
}

func (a *researchDeduplicatingAction) Execute(ctx context.Context, request ActionRequest) (ActionResult, error) {
	var executorIdentity *string
	if err := a.pool.QueryRow(ctx, `select executor_identity from agent_runs where id=$1`, request.Attempt.RunID).Scan(&executorIdentity); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return a.action.Execute(ctx, request)
		}
		return ActionResult{}, err
	}
	if executorIdentity == nil || *executorIdentity != "research_root" {
		return a.action.Execute(ctx, request)
	}
	if isFrozenPrefixResearchDefinition(request.Definition) {
		paused, err := researchPausedForAction(ctx, a.pool, request.Attempt.RunID, request.ActionID, a.action.Definition().Name)
		if err != nil {
			return ActionResult{}, err
		}
		if paused {
			return ActionResult{Status: ActionDomainError, Error: researchToolPausedError(a.action.Definition().Name)}, nil
		}
	}
	rows, err := a.pool.Query(ctx, `select payload from agent_run_checkpoints where run_id=$1 and kind='action_proposal' order by sequence_no`, request.Attempt.RunID)
	if err != nil {
		return ActionResult{}, err
	}
	defer rows.Close()
	payloads := make([][]byte, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return ActionResult{}, err
		}
		payloads = append(payloads, payload)
	}
	if err := rows.Err(); err != nil {
		return ActionResult{}, err
	}
	earlier, matches := researchActionMatches(payloads, a.action.Definition().Name, request.Input)
	if matches < 2 {
		return a.action.Execute(ctx, request)
	}
	if a.replay && researchReplaysRepeat(request.Definition, matches) {
		earlierResult, err := PostgresCheckpointResultStore{Pool: a.pool}.GetActionResult(ctx, request.Attempt.RunID, earlier)
		if err != nil && !errors.Is(err, ErrToolResultExpired) {
			return ActionResult{}, err
		}
		if err == nil && earlierResult.Status == ActionSucceeded {
			output, err := withResearchReplayNote(earlierResult.Output, request.Attempt.RunID, earlier)
			if err != nil {
				return ActionResult{}, err
			}
			return ActionResult{Status: ActionSucceeded, Output: output}, nil
		}
	}
	return ActionResult{Status: ActionDomainError, Error: researchDuplicateActionError(request.Attempt.RunID, earlier)}, nil
}

// researchReplaysRepeat reports whether a call seen matches times, this one
// included, is answered from the earlier result. Only the first repeat is:
// a third identical call is a loop and keeps the duplicate error that feeds
// the repeat circuit breaker.
func researchReplaysRepeat(definition agentcatalog.Reference, matches int) bool {
	return definition.Identity == "research.executor" && definition.Version >= researchRepeatReplayVersion && matches == 2
}

// withResearchReplayNote tells the model a read page came from its earlier
// call, so it pages on with read_tool_result rather than calling read_url
// again. Other outputs, such as a cached-page projection that already names
// its read tool, or a reader delegation's own note, pass through unchanged.
func withResearchReplayNote(output json.RawMessage, runID, earlier string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output, &fields); err != nil {
		return output, nil
	}
	if _, page := fields["markdown"]; !page {
		return output, nil
	}
	if _, noted := fields["note"]; noted {
		return output, nil
	}
	note, err := json.Marshal(fmt.Sprintf("Already read as %s; this is that stored page, not a new fetch. To see an earlier page again, call read_tool_result with result_ref %q instead of read_url.", earlier, "run:"+runID+"/checkpoint:"+earlier))
	if err != nil {
		return nil, err
	}
	fields["note"] = note
	return json.Marshal(fields)
}

// researchDuplicateActionError points the model at the earlier identical
// call's checkpointed result instead of leaving it to guess and retry.
func researchDuplicateActionError(runID, earlierActionID string) *ActionError {
	return &ActionError{
		Kind: "domain", Code: "research_duplicate_action",
		Message:    fmt.Sprintf("An identical call already ran in this Research Run as %s; it was not repeated.", earlierActionID),
		Suggestion: fmt.Sprintf("Use that earlier result: it is in your context, or page it with read_tool_result result_ref %q. Otherwise choose a different URL or query.", "run:"+runID+"/checkpoint:"+earlierActionID),
	}
}

func hasRepeatedResearchAction(payloads [][]byte, name string, input json.RawMessage) bool {
	_, repeated := repeatedResearchAction(payloads, name, input)
	return repeated
}

// repeatedResearchAction reports whether the current proposal repeats an
// earlier identical call, and that earlier call's action id.
func repeatedResearchAction(payloads [][]byte, name string, input json.RawMessage) (string, bool) {
	first, matches := researchActionMatches(payloads, name, input)
	return first, matches > 1
}

// researchActionMatches counts the proposals of name with this canonical
// input, the current one included, and returns the first one's action id.
func researchActionMatches(payloads [][]byte, name string, input json.RawMessage) (string, int) {
	want, err := CanonicalJSONObject(input)
	if err != nil {
		return "", 0
	}
	first := ""
	matches := 0
	for _, raw := range payloads {
		var proposal proposalCheckpointPayload
		if json.Unmarshal(raw, &proposal) != nil {
			continue
		}
		for _, action := range proposal.Actions {
			if action.Name != name {
				continue
			}
			got, err := CanonicalJSONObject(action.Input)
			if err == nil && bytes.Equal(got, want) {
				matches++
				if matches == 1 {
					first = action.ActionID
				}
			}
		}
	}
	return first, matches
}
