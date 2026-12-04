package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/agentobs"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/huangxinxinyu/nano-notebook/internal/promptcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/skillcatalog"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ResearchPlanningRuntime struct {
	base    *PostgresRuntime
	pool    *pgxpool.Pool
	prompts promptcatalog.Catalog
	skills  skillcatalog.Catalog
}

func (*ResearchPlanningRuntime) InvalidModelResponseRetryLimit() int { return 2 }

func NewResearchPlanningRuntime(pool *pgxpool.Pool, prompts promptcatalog.Catalog, skills skillcatalog.Catalog) (*ResearchPlanningRuntime, error) {
	if pool == nil {
		return nil, errors.New("Research Planning Runtime requires PostgreSQL")
	}
	if _, ok := prompts.Resolve("agent.deep-research-planner", 1); !ok {
		return nil, errors.New("Research planner Prompt is missing")
	}
	return &ResearchPlanningRuntime{base: NewPostgresRuntime(pool, "", nil), pool: pool, prompts: prompts, skills: skills}, nil
}

func (r *ResearchPlanningRuntime) Load(ctx context.Context, attempt Attempt) (Execution, error) {
	return r.base.Load(ctx, attempt)
}

func (r *ResearchPlanningRuntime) RecordModelUsage(ctx context.Context, attempt Attempt, usage models.ModelCallMetadata) error {
	return r.base.RecordModelUsage(ctx, attempt, usage)
}

func (r *ResearchPlanningRuntime) ModelBudgetExhausted(ctx context.Context, attempt Attempt) (bool, error) {
	return r.base.ModelBudgetExhausted(ctx, attempt)
}

func (r *ResearchPlanningRuntime) LoadCheckpointPrefix(ctx context.Context, attempt Attempt) (CheckpointPrefix, error) {
	return r.base.LoadCheckpointPrefix(ctx, attempt)
}

func (r *ResearchPlanningRuntime) CheckAuthority(ctx context.Context, attempt Attempt) error {
	return r.base.CheckAuthority(ctx, attempt)
}

func (r *ResearchPlanningRuntime) AppendCheckpoint(ctx context.Context, attempt Attempt, checkpoint PendingCheckpoint) (Checkpoint, error) {
	return r.base.AppendCheckpoint(ctx, attempt, checkpoint)
}

func (r *ResearchPlanningRuntime) BuildDecisionRequest(ctx context.Context, execution Execution, prefix CheckpointPrefix, definitions []models.ActionDefinition) (models.ModelRequest, error) {
	if prefix.Final != nil {
		return models.ModelRequest{}, errors.New("Research Plan Final Draft does not require another decision")
	}
	var requestText, promptReference string
	var skillAllowlist []byte
	err := r.pool.QueryRow(ctx, `
		select message.content,definition.prompt_bindings->>'planner',definition.skill_allowlist
		from research_sessions session
		join chat_messages message on message.id=session.input_message_id
		join agent_runs run on run.id=session.planning_run_id
		join agent_definition_versions definition
		  on definition.definition_identity=run.definition_identity and definition.definition_version=run.definition_version
		where session.planning_run_id=$1 and session.status='planning'
	`, execution.RunID).Scan(&requestText, &promptReference, &skillAllowlist)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.ModelRequest{}, ErrLeaseLost
	}
	if err != nil {
		return models.ModelRequest{}, err
	}
	promptIdentity, promptVersion, err := parseVersionedIdentity(promptReference)
	if err != nil {
		return models.ModelRequest{}, err
	}
	prompt, ok := r.prompts.Resolve(promptIdentity, promptVersion)
	if !ok {
		return models.ModelRequest{}, fmt.Errorf("Research planner Prompt %s is unavailable", promptReference)
	}
	var skillReferences []string
	if err := json.Unmarshal(skillAllowlist, &skillReferences); err != nil {
		return models.ModelRequest{}, err
	}
	sort.Strings(skillReferences)
	system := strings.TrimSpace(prompt.Content) + "\n\nAvailable Skill summaries (full instructions require read_skill):"
	for _, reference := range skillReferences {
		identity, version, parseErr := parseVersionedIdentity(reference)
		if parseErr != nil {
			return models.ModelRequest{}, parseErr
		}
		skill, exists := r.skills.Resolve(identity, version)
		if !exists {
			return models.ModelRequest{}, fmt.Errorf("Research planner Skill %s is unavailable", reference)
		}
		system += fmt.Sprintf("\n- %s: %s — %s", reference, skill.Name, skill.Description)
	}
	system += "\n\n" + researchPlanningContext(time.Now(), execution.TimeZone)
	if hint := memberLanguageHint(requestText); hint != "" {
		system += "\n\n" + hint
	}
	submission := isResearchPlanSubmissionExecution(execution)
	markdown := isResearchPlanMarkdownExecution(execution)
	switch {
	case markdown:
		system += "\n\n" + researchPlanMarkdownContract
	case submission:
		system += "\n\n" + researchPlanSubmissionContract
	default:
		system += "\n\n" + researchPlanOutputContract
	}
	turns, err := r.planningLaneTurns(ctx, execution, prefix, requestText)
	if err != nil {
		return models.ModelRequest{}, err
	}
	lane, err := ProjectChatLane(ctx, ChatLane{Turns: turns}, nil)
	if err != nil {
		return models.ModelRequest{}, err
	}
	request := buildProjectedRequest(execution, system, lane, definitions)
	request.InvocationPolicy = execution.ModelInvocation
	if markdown && !offersAction(definitions, proposeResearchPlanActionName) {
		request.Messages = append(request.Messages, models.ModelMessage{Role: models.RoleSystem, Content: researchPlanMarkdownToolsClosedContract})
	} else if submission && !markdown && !offersAction(definitions, submitResearchPlanActionName) {
		// Once the Action budget is spent no tool is offered, the submit
		// tool included. The note goes last so the system prefix stays
		// cached.
		request.Messages = append(request.Messages, models.ModelMessage{Role: models.RoleSystem, Content: researchPlanToolsClosedContract})
	}
	return request, nil
}

func offersAction(definitions []models.ActionDefinition, name string) bool {
	for _, definition := range definitions {
		if definition.Name == name {
			return true
		}
	}
	return false
}

// planningLaneTurns projects the whole planning conversation: the original
// request, then each plan revision turn with the plan version it revises.
// Every earlier planning Run contributes its full checkpointed transcript.
func (r *ResearchPlanningRuntime) planningLaneTurns(ctx context.Context, execution Execution, prefix CheckpointPrefix, requestText string) ([]ChatLaneTurn, error) {
	rows, err := r.pool.Query(ctx, `
		select turn.turn_no,turn.run_id,turn.input_message_id,message.content,coalesce(plan.version,0),coalesce(plan.plan_json::text,'')
		from research_planning_turns turn
		join research_sessions session on session.id=turn.session_id
		join chat_messages message on message.id=turn.input_message_id
		left join research_plan_versions plan on plan.session_id=turn.session_id and plan.version=turn.base_plan_version
		where session.planning_run_id=$1
		order by turn.turn_no
	`, execution.RunID)
	if err != nil {
		return nil, err
	}
	type storedTurn struct {
		turnNo           int
		runID, messageID string
		content          string
		planVersion      int
		planJSON         string
	}
	stored := make([]storedTurn, 0)
	for rows.Next() {
		var turn storedTurn
		if err := rows.Scan(&turn.turnNo, &turn.runID, &turn.messageID, &turn.content, &turn.planVersion, &turn.planJSON); err != nil {
			rows.Close()
			return nil, err
		}
		stored = append(stored, turn)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	current := ChatLaneRun{RunID: execution.RunID, Prefix: &prefix}
	if len(stored) == 0 {
		return []ChatLaneTurn{{MessageID: execution.InputMessageID, Content: requestText, Runs: []ChatLaneRun{current}}}, nil
	}
	turns := make([]ChatLaneTurn, 0, len(stored))
	for _, turn := range stored {
		run := current
		if turn.runID != execution.RunID {
			checkpoints, err := loadRunCheckpoints(ctx, r.pool, turn.runID)
			if err != nil {
				return nil, err
			}
			run = ChatLaneRun{RunID: turn.runID, Checkpoints: checkpoints}
		}
		turns = append(turns, ChatLaneTurn{MessageID: turn.messageID, Content: planningTurnContent(turn.turnNo, turn.content, turn.planVersion, turn.planJSON), Runs: []ChatLaneRun{run}})
	}
	return turns, nil
}

func planningTurnContent(turnNo int, message string, planVersion int, planJSON string) string {
	if turnNo == 0 {
		return message
	}
	if planJSON == "" {
		return "The Member asks to revise the proposed Research Plan:\n" + message
	}
	return fmt.Sprintf("The Member asks to revise Research Plan version %d. The current plan, including any edits the Member made directly, is:\n%s\n\nRevision request:\n%s\n\nRevise the plan. Ask with request_user_input only if the request leaves a consequential decision open; otherwise return the complete revised plan.", planVersion, planJSON, message)
}

// memberLanguageHint names the Member's language when the request is mostly
// Chinese or English. Without it the planner drifts towards the language of
// its system text or its search results: English for Chinese requests, and
// Japanese for an English request about Japan once Japanese statistics pages
// came back from search.
func memberLanguageHint(request string) string {
	han, latin, letters := 0, 0, 0
	for _, character := range request {
		switch {
		case unicode.Is(unicode.Han, character):
			han++
		case character < unicode.MaxASCII && unicode.IsLetter(character):
			latin++
			letters++
		case unicode.IsLetter(character):
			letters++
		}
	}
	if han > 0 && han*2 >= letters/4 {
		return "Member language: Chinese. Write every request_user_input question, option, and description, and the whole plan, in Simplified Chinese; keep proper names such as paper or product titles as they are. This sets only the language you write in: it never limits the language, region, or origin of sources, and English-language papers and documentation remain fully in scope."
	}
	if latin > 0 && (han+letters-latin)*20 <= latin {
		return "Member language: English. Write every request_user_input question, option, and description, and the whole plan, in English, whatever the language of the subject's country or of the sources you find; keep proper names such as paper or product titles as they are. This sets only the language you write in: it never limits the language, region, or origin of sources."
	}
	return ""
}

// researchPlanOutputContract restates the Final format last, where models
// that otherwise write the plan as a Markdown document see it.
const researchPlanOutputContract = "Output contract: your Final message is the plan JSON object itself, starting with { and ending with }. Write no heading, preface, summary, Markdown, or code fence around it; the Member reads the plan rendered from that object."

// researchPlanSubmissionContract replaces it from planner v21, where the plan
// is the arguments of submit_research_plan.
const researchPlanSubmissionContract = "Output contract: hand the finished plan over by calling submit_research_plan alone, with the plan fields as its arguments. That call ends planning. Never write the plan, a heading, or a summary of it in your message text."

// researchPlanToolsClosedContract tells a v21 planner whose Action budget is
// spent that its answer must now be the plan text itself.
const researchPlanToolsClosedContract = "No tools are offered for this decision because the planning budget is spent, so submit_research_plan is unavailable. Do not ask the Member anything more: record open choices as assumptions in scope. Your message is now the plan JSON object itself, starting with { and ending with }, with the fields submit_research_plan takes. Write no heading, Markdown, or code fence around it."

// researchPlanMarkdownContract replaces it from planner v22, where the plan
// is one Markdown string passed to propose_research_plan.
const researchPlanMarkdownContract = "Output contract: hand the finished plan over by calling propose_research_plan alone, with the whole plan as one Markdown string. That call ends planning. Never write the plan, a heading, or a summary of it in your message text."

// researchPlanMarkdownToolsClosedContract tells a v22 planner whose Action
// budget is spent that its message is now the Markdown plan itself.
const researchPlanMarkdownToolsClosedContract = "No tools are offered for this decision because the planning budget is spent, so propose_research_plan is unavailable. Do not ask the Member anything more: record open choices as assumptions in scope. Your message is now the whole plan as Markdown, with the same headings propose_research_plan takes, and nothing else."

// researchPlanningContext gives the planner the Member's local date. The time
// zone only decides which day it is and is not named: "in Asia/Shanghai" read
// as a hint that the Member is Chinese, and the planner asked an English
// request's questions in Chinese.
func researchPlanningContext(now time.Time, timeZone string) string {
	location, err := time.LoadLocation(timeZone)
	if err != nil {
		location = time.UTC
	}
	return fmt.Sprintf("Operational planning context: the current date is %s. This is supplied to prevent stale or fabricated dates; it does not create a date cutoff unless the Member requested one.", now.In(location).Format("2006-01-02"))
}

func (*ResearchPlanningRuntime) PrepareDecisionResponse(_ context.Context, execution Execution, _ CheckpointPrefix, decision models.ModelDecision) (models.ModelDecision, error) {
	if isResearchPlanMarkdownExecution(execution) {
		return prepareMarkdownPlanDecision(decision)
	}
	submission := isResearchPlanSubmissionExecution(execution)
	if submission {
		// A submit_research_plan call is the plan Final: nothing is
		// executed and no further model call is made. This also takes a
		// submit written as text markup after the tools were closed.
		plan, submitted, err := submittedResearchPlan(decision.Proposal)
		if err != nil {
			return models.ModelDecision{}, fmt.Errorf("%w; call submit_research_plan again with every field fixed", err)
		}
		if submitted {
			return models.ModelDecision{Final: &models.FinalDraft{Text: string(plan)}}, nil
		}
	}
	if decision.Final == nil {
		return decision, nil
	}
	candidate := researchPlanCandidate(decision.Final.Text)
	var plan json.RawMessage
	var err error
	if submission && json.Valid([]byte(candidate)) {
		// A v21 plan written as text has the submit fields, so it is
		// read the same way as the tool arguments.
		plan, err = researchPlanFromSubmission(json.RawMessage(candidate))
	} else {
		plan, err = ValidateResearchPlanJSON(candidate)
	}
	if err != nil {
		if submission {
			return models.ModelDecision{}, fmt.Errorf("%w; your message began with %q. Hand the plan over by calling submit_research_plan; if no tool is offered, write only the plan object starting with {", err, researchPlanResponseHead(decision.Final.Text))
		}
		return models.ModelDecision{}, fmt.Errorf("%w; your response began with %q, so return only the plan object starting with {", err, researchPlanResponseHead(decision.Final.Text))
	}
	// Research questions are content, not a contract: the planner prompt asks
	// for "— Decides: … — Settled by: …" on each question, but a plan that words
	// them differently, or leaves them out, is accepted rather than sent back
	// for a rewrite. A rewrite on DeepSeek V4 Pro takes about 100 seconds, and
	// strict matching once rejected every question for writing "Decides：" with
	// a full-width colon until the Attempt timed out.
	prepared := decision
	final := *decision.Final
	final.Text = string(plan)
	prepared.Final = &final
	return prepared, nil
}

func (r *ResearchPlanningRuntime) PublishFinal(ctx context.Context, attempt Attempt, draft models.FinalDraft) error {
	plan, err := ValidateResearchPlanJSON(draft.Text)
	if err != nil {
		return err
	}
	traceCtx, traceScope, err := r.base.beginTraceScope(ctx)
	if err != nil {
		return err
	}
	defer traceScope.Rollback()
	tx, err := r.base.workerTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockCheckpointAuthority(ctx, tx, attempt); err != nil {
		return err
	}
	checkpoints, err := loadRunCheckpoints(ctx, tx, attempt.RunID)
	if err != nil {
		return err
	}
	prefix, err := LoadCheckpointPrefix(ctx, checkpoints)
	if err != nil {
		return err
	}
	storedHash, storedErr := finalDraftSHA256(valueOrEmptyFinal(prefix.Final))
	expectedHash, expectedErr := finalDraftSHA256(draft)
	if prefix.Final == nil || storedErr != nil || expectedErr != nil || storedHash != expectedHash {
		return invalidCheckpoint("Research Plan publication does not match accepted Final Draft")
	}
	var sessionID string
	if err := tx.QueryRow(ctx, `
		select id from research_sessions
		where planning_run_id=$1 and status='planning'
		for update
	`, attempt.RunID).Scan(&sessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		return err
	}
	if err := storeConfiguredFinalResult(ctx, tx, attempt.RunID, draft.Text); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		insert into research_plan_versions(session_id,version,plan_json,producer_run_id,created_by)
		values($1,(select coalesce(max(version),0)+1 from research_plan_versions where session_id=$1),$2::jsonb,$3,'model')
	`, sessionID, string(plan), attempt.RunID); err != nil {
		return err
	}
	if tag, err := tx.Exec(ctx, `
		update research_sessions set status='awaiting_confirmation',updated_at=now()
		where id=$1 and status='planning'
	`, sessionID); err != nil || tag.RowsAffected() != 1 {
		if err != nil {
			return err
		}
		return ErrLeaseLost
	}
	if tag, err := tx.Exec(ctx, `
		update agent_runs set status='completed',finished_at=now(),updated_at=now()
		where id=$1 and status='running' and output_message_id is null
	`, attempt.RunID); err != nil || tag.RowsAffected() != 1 {
		if err != nil {
			return err
		}
		return ErrLeaseLost
	}
	if tag, err := tx.Exec(ctx, `
		update agent_jobs set status='succeeded',lease_token=null,lease_expires_at=null,finished_at=now(),updated_at=now()
		where id=$1 and run_id=$2 and status='running' and lease_token=$3::uuid
	`, attempt.JobID, attempt.RunID, attempt.LeaseToken); err != nil || tag.RowsAffected() != 1 {
		if err != nil {
			return err
		}
		return ErrLeaseLost
	}
	if err := RecordRunTerminalInTx(traceCtx, tx, attempt.RunID, RunTerminalTrace{
		RunStatus: "completed", SpanStatus: agentobs.StatusOK, AttemptNo: attempt.AttemptNo,
	}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `select pg_notify('nano_agent_runs',$1)`, attempt.RunID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	publishCommittedTrace(traceCtx, traceScope)
	return nil
}

func (r *ResearchPlanningRuntime) Fail(ctx context.Context, attempt Attempt, errorCode string) error {
	if err := r.base.Fail(ctx, attempt, errorCode); err != nil {
		return err
	}
	tx, err := r.base.workerTx(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(context.WithoutCancel(ctx), `
		update research_sessions set status='failed',error_code=$2,updated_at=now()
		where planning_run_id=$1 and status='planning'
	`, attempt.RunID, errorCode); err != nil {
		return err
	}
	return tx.Commit(context.WithoutCancel(ctx))
}

func parseVersionedIdentity(reference string) (string, int, error) {
	parsed, err := agentcatalog.ParseReference(reference)
	if err != nil {
		return "", 0, err
	}
	return parsed.Identity, parsed.Version, nil
}

// researchPlanCandidate takes the plan object out of a model response that
// wraps it in a Markdown fence or a sentence of prose. The object itself is
// then validated as strictly as a Member's edit.
func researchPlanCandidate(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}") {
		return text
	}
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return text
	}
	return text[start : end+1]
}

func researchPlanResponseHead(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > 80 {
		runes = runes[:80]
	}
	return string(runes)
}

func ValidateResearchPlanJSON(value string) (json.RawMessage, error) {
	text := strings.TrimSpace(value)
	decoder := json.NewDecoder(bytes.NewBufferString(text))
	var object map[string]json.RawMessage
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, fmt.Errorf("Research Plan must be one JSON object%s", researchPlanSyntaxDetail(text, err))
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("Research Plan contains trailing content")
	}
	wantStrings := []string{"title", "objective"}
	wantLists := []string{"research_questions", "investigation_tracks", "source_strategy", "analysis_method", "deliverable_outline", "completion_criteria", "clarifying_questions"}
	known := map[string]bool{"scope": true}
	for _, key := range append(append([]string{}, wantStrings...), wantLists...) {
		known[key] = true
	}
	var missing, unknown []string
	for key := range known {
		if _, ok := object[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range object {
		if !known[key] {
			unknown = append(unknown, key)
		}
	}
	if len(missing) > 0 || len(unknown) > 0 {
		sort.Strings(missing)
		sort.Strings(unknown)
		return nil, fmt.Errorf("Research Plan fields are wrong: missing %v, unknown %v", missing, unknown)
	}
	for _, key := range wantStrings {
		var text string
		if json.Unmarshal(object[key], &text) != nil || strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("Research Plan %s must be a non-empty string, got %s", key, researchPlanJSONKind(object[key]))
		}
	}
	var scope string
	if err := json.Unmarshal(object["scope"], &scope); err != nil {
		scopeItems, ok := researchPlanStringList(object["scope"])
		if !ok || len(scopeItems) == 0 {
			return nil, fmt.Errorf("Research Plan scope must be a non-empty string, got %s", researchPlanJSONKind(object["scope"]))
		}
		scope = strings.Join(scopeItems, "\n")
		object["scope"], _ = json.Marshal(scope)
	}
	if strings.TrimSpace(scope) == "" {
		return nil, errors.New("Research Plan scope must be a non-empty string")
	}
	for _, key := range wantLists {
		values, ok := researchPlanStringList(object[key])
		if !ok {
			return nil, fmt.Errorf("Research Plan %s must be an array of strings, got %s", key, researchPlanJSONKind(object[key]))
		}
		if key != "clarifying_questions" && len(values) == 0 {
			return nil, fmt.Errorf("Research Plan %s must contain at least one string", key)
		}
		object[key], _ = json.Marshal(values)
	}
	canonical, err := json.Marshal(object)
	return canonical, err
}

// researchPlanStringList accepts the list shapes models write for a plan
// field: an array of strings, one string, an object of named strings, or an
// array of such objects, and flattens them to non-empty strings.
func researchPlanStringList(raw json.RawMessage) ([]string, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, false
	}
	var flatten func(any) (string, bool)
	flatten = func(item any) (string, bool) {
		switch typed := item.(type) {
		case string:
			return strings.TrimSpace(typed), true
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, key := range keys {
				text, ok := flatten(typed[key])
				if !ok {
					return "", false
				}
				if text != "" {
					parts = append(parts, key+": "+text)
				}
			}
			return strings.Join(parts, "; "), true
		case []any:
			parts := make([]string, 0, len(typed))
			for _, element := range typed {
				text, ok := flatten(element)
				if !ok {
					return "", false
				}
				if text != "" {
					parts = append(parts, text)
				}
			}
			return strings.Join(parts, "; "), true
		}
		return "", false
	}
	var items []any
	switch typed := value.(type) {
	case []any:
		items = typed
	case string, map[string]any:
		items = []any{typed}
	default:
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := flatten(item)
		if !ok {
			return nil, false
		}
		if text != "" {
			out = append(out, text)
		}
	}
	return out, true
}

func researchPlanJSONKind(raw json.RawMessage) string {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "invalid JSON"
	}
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case []any:
		return "an array that is not all strings"
	case map[string]any:
		return "an object"
	case bool:
		return "a boolean"
	default:
		return "a number"
	}
}

// researchPlanSyntaxDetail locates a JSON syntax error, such as an unescaped
// ASCII quote inside Chinese text, so the model can fix that spot.
func researchPlanSyntaxDetail(text string, err error) string {
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		return ""
	}
	offset := int(syntax.Offset)
	start, end := max(0, offset-60), min(len(text), offset+20)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	return fmt.Sprintf(": %v at byte %d near %q; escape any double quote inside a string as \\\" or use 「」", syntax, offset, text[start:end])
}
