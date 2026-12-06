package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type researchSourceImportBarrier interface {
	WaitIfPending(context.Context, ActionRequest) (bool, error)
}

type postgresResearchSourceImportBarrier struct {
	pool *pgxpool.Pool
}

// WaitIfPending moves only the current leased Attempt to waiting. No action
// result is checkpointed, so replay resumes the same immutable assembly action
// after every imported Source reaches a terminal admission state.
func (b postgresResearchSourceImportBarrier) WaitIfPending(ctx context.Context, request ActionRequest) (bool, error) {
	if request.Definition.Identity != "research.executor" || request.Definition.Version < 9 {
		return false, nil
	}
	if b.pool == nil || strings.TrimSpace(request.Attempt.RunID) == "" {
		return false, errors.New("Research Source import barrier is unavailable")
	}
	traceCtx := ctx
	var traceScope *TraceScope
	if _, ok := TraceScopeFromContext(ctx); !ok {
		traceScope, err := NewTraceScope(DiscardTraceSink{})
		if err != nil {
			return false, err
		}
		traceCtx = ContextWithTraceScope(ctx, traceScope)
		defer traceScope.Rollback()
	}
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local role nano_worker`); err != nil {
		return false, err
	}

	// Source workers lock the Source and processing Job before terminalizing
	// them. Taking the same locks first closes the check-to-wait lost-wakeup
	// race without holding the Agent Job lock while waiting on Source work.
	rows, err := tx.Query(ctx, `
		select source.state,job.status,imported.barrier_observed_attempt_no
		from research_source_imports imported
		join source_sources source on source.id=imported.source_id
		join source_processing_jobs job on job.id=imported.processing_job_id
		where (imported.run_id=$1 or (nano_research_root_run($1)=$1 and nano_research_root_run(imported.run_id)=$1))
		order by source.id,job.id
		for update of imported,source,job
	`, request.Attempt.RunID)
	if err != nil {
		return false, err
	}
	pending := false
	refreshRequired := false
	for rows.Next() {
		var sourceState, jobStatus string
		var observedAttempt *int
		if err := rows.Scan(&sourceState, &jobStatus, &observedAttempt); err != nil {
			rows.Close()
			return false, err
		}
		if !researchSourceImportTerminal(sourceState, jobStatus) {
			pending = true
		}
		if observedAttempt == nil {
			refreshRequired = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	if !pending && !refreshRequired {
		return false, tx.Commit(ctx)
	}
	if err := lockCheckpointAuthority(ctx, tx, request.Attempt); err != nil {
		return false, err
	}
	var identity, executor string
	var version int
	if err := tx.QueryRow(ctx, `select definition_identity,definition_version,executor_identity from agent_runs where id=$1`, request.Attempt.RunID).Scan(&identity, &version, &executor); err != nil {
		return false, err
	}
	if identity != request.Definition.Identity || version != request.Definition.Version || executor != "research_root" {
		return false, ErrLeaseLost
	}
	if _, err := tx.Exec(ctx, `
		update research_source_imports
		set barrier_observed_attempt_no=$2
		where (run_id=$1 or (nano_research_root_run($1)=$1 and nano_research_root_run(run_id)=$1)) and barrier_observed_attempt_no is null
	`, request.Attempt.RunID, request.Attempt.AttemptNo); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		update agent_jobs
		set status='waiting',lease_token=null,lease_expires_at=null,updated_at=now()
		where id=$1 and run_id=$2 and status='running' and lease_token=$3::uuid and attempt_no=$4
	`, request.Attempt.JobID, request.Attempt.RunID, request.Attempt.LeaseToken, request.Attempt.AttemptNo)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() != 1 {
		return false, ErrLeaseLost
	}
	if err := RecordAttemptWaitingInTx(traceCtx, tx, request.Attempt.RunID, request.Attempt.JobID, request.Attempt.AttemptNo); err != nil {
		return false, err
	}
	if !pending {
		runTag, err := tx.Exec(ctx, `update agent_runs set status='queued',updated_at=now() where id=$1 and status='running'`, request.Attempt.RunID)
		if err != nil {
			return false, err
		}
		jobTag, err := tx.Exec(ctx, `update agent_jobs set status='queued',available_at=now(),updated_at=now() where id=$1 and run_id=$2 and status='waiting'`, request.Attempt.JobID, request.Attempt.RunID)
		if err != nil {
			return false, err
		}
		if runTag.RowsAffected() != 1 || jobTag.RowsAffected() != 1 {
			return false, ErrLeaseLost
		}
		if _, err := tx.Exec(ctx, `select pg_notify('nano_agent_jobs',$1)`, request.Attempt.JobID); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(ctx, `select pg_notify('nano_agent_runs',$1)`, request.Attempt.RunID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	if traceScope != nil {
		_ = traceScope.PublishAfterCommit(traceCtx)
	}
	return true, nil
}

func researchSourceImportTerminal(sourceState, jobStatus string) bool {
	return sourceState == "ready" || sourceState == "failed" ||
		(sourceState == "qualifying" && jobStatus == "succeeded")
}

// AttachResearchSourceEvidenceInTx extends only a live source-first Research
// Run's pinned scope, after Source completion proved an active Evidence
// Revision and verified active-index projection.
func AttachResearchSourceEvidenceInTx(ctx context.Context, tx pgx.Tx, sourceID, revisionID string) error {
	if tx == nil || strings.TrimSpace(sourceID) == "" || strings.TrimSpace(revisionID) == "" {
		return errors.New("Research Source Evidence attachment is incomplete")
	}
	var notebookID, indexVersionID string
	if err := tx.QueryRow(ctx, `
		select source.notebook_id,build.index_version_id
		from source_sources source
		join source_evidence_revisions revision
			on revision.id=$2 and revision.source_id=source.id and revision.status='active'
		join retrieval_source_index_builds build
			on build.revision_id=revision.id and build.source_id=source.id
			and build.notebook_id=source.notebook_id and build.status='verified'
		join retrieval_index_versions version
			on version.id=build.index_version_id and version.status='active'
		where source.id=$1 and source.state='ready'
	`, sourceID, revisionID).Scan(&notebookID, &indexVersionID); err != nil {
		return err
	}
	// Serialize scope expansion with spawn_agent's root lock. A new child
	// either copies the committed pins or participates in this expansion.
	// Without this lock, a child spawned after the family snapshot could miss
	// verified Sources forever. Root-first locking also orders concurrent imports.
	rootRows, err := tx.Query(ctx, `select run.id from agent_runs run
		where run.id in (select nano_research_root_run(imported.run_id)
			from research_source_imports imported where imported.source_id=$1)
		order by run.id for update of run`, sourceID)
	if err != nil {
		return err
	}
	for rootRows.Next() {
	}
	err = rootRows.Err()
	rootRows.Close()
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		select distinct run.id
		from research_source_imports imported
		join agent_runs run on nano_research_root_run(run.id)=nano_research_root_run(imported.run_id)
		where imported.source_id=$1 and run.runtime_kind='configured'
			and run.definition_identity='research.executor' and run.definition_version>=9
			and run.executor_identity='research_root' and run.status in ('queued','running')
		order by run.id
	`, sourceID)
	if err != nil {
		return err
	}
	runIDs := make([]string, 0)
	for rows.Next() {
		var runID string
		if err := rows.Scan(&runID); err != nil {
			rows.Close()
			return err
		}
		runIDs = append(runIDs, runID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, runID := range runIDs {
		var incompatible int
		if err := tx.QueryRow(ctx, `
			select count(*) from agent_run_evidence_set
			where run_id=$1 and index_version_id<>$2
		`, runID, indexVersionID).Scan(&incompatible); err != nil {
			return err
		}
		if incompatible != 0 {
			if _, err := tx.Exec(ctx, `update research_source_imports set retrieval_error_code='index_scope_conflict' where run_id=$1 and source_id=$2`, runID, sourceID); err != nil {
				return err
			}
			continue
		}
		var ordinal int
		if err := tx.QueryRow(ctx, `select coalesce(max(ordinal),-1)+1 from agent_run_evidence_set where run_id=$1`, runID).Scan(&ordinal); err != nil {
			return err
		}
		if ordinal > 49 {
			if _, err := tx.Exec(ctx, `update research_source_imports set retrieval_error_code='source_scope_limit' where run_id=$1 and source_id=$2`, runID, sourceID); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `
			insert into agent_run_evidence_set(run_id,ordinal,notebook_id,source_id,evidence_revision_id,index_version_id)
			values($1,$2,$3,$4,$5,$6)
			on conflict(run_id,source_id) do nothing
		`, runID, ordinal, notebookID, sourceID, revisionID, indexVersionID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update research_source_imports set retrieval_error_code=null where run_id=$1 and source_id=$2`, runID, sourceID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			update agent_runs
			set selected_source_count=(select count(*) from agent_run_evidence_set where run_id=$1),updated_at=now()
			where id=$1 and status in ('queued','running')
		`, runID); err != nil {
			return err
		}
	}
	return nil
}

// WakeResearchSourceImportWaitersInTx requeues every live Research Run whose
// imported Sources are now all Ready, Failed, or held for admission review.
// It must run in the same transaction that terminalizes the Source.
func WakeResearchSourceImportWaitersInTx(ctx context.Context, tx pgx.Tx, sourceID string) error {
	if tx == nil || strings.TrimSpace(sourceID) == "" {
		return errors.New("Research Source waiter wake is incomplete")
	}
	// An Attempt parked on this one Source (waitForResearchSourceImport) is
	// queued until its deadline; make it runnable now. A wait whose action
	// already has a result is stale and must not wake its Run.
	if _, err := tx.Exec(ctx, `
		with woken as (
			update agent_jobs job set available_at=now(),updated_at=now()
			from agent_source_import_waits wait
			join agent_runs run on run.id=wait.run_id
			where wait.source_id=$1 and wait.deadline_at>now() and job.run_id=wait.run_id and run.status='queued' and job.status='queued'
				and job.available_at>now()
				and not exists(select 1 from agent_run_checkpoints checkpoint where checkpoint.run_id=wait.run_id
					and checkpoint.action_id=wait.action_id and checkpoint.kind='action_result')
			returning job.id
		)
		select pg_notify('nano_agent_jobs',id) from woken
	`, sourceID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `select distinct run.id from research_source_imports imported
		join agent_runs run on run.id=imported.run_id or run.id=nano_research_root_run(imported.run_id)
		where imported.source_id=$1 order by run.id`, sourceID)
	if err != nil {
		return err
	}
	runIDs := make([]string, 0)
	for rows.Next() {
		var runID string
		if err := rows.Scan(&runID); err != nil {
			rows.Close()
			return err
		}
		runIDs = append(runIDs, runID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, runID := range runIDs {
		var allTerminal bool
		if err := tx.QueryRow(ctx, `
			select exists(select 1 from research_source_imports imported where (imported.run_id=$1 or (nano_research_root_run($1)=$1 and nano_research_root_run(imported.run_id)=$1)))
			and not exists(
				select 1
				from research_source_imports imported
				left join source_sources source on source.id=imported.source_id
				left join source_processing_jobs job on job.id=imported.processing_job_id
				where (imported.run_id=$1 or (nano_research_root_run($1)=$1 and nano_research_root_run(imported.run_id)=$1)) and not (
					imported.source_id is null or source.state in ('ready','failed') or
					(source.state='qualifying' and job.status='succeeded')
				)
			)
		`, runID).Scan(&allTerminal); err != nil {
			return err
		}
		if !allTerminal {
			continue
		}
		runTag, err := tx.Exec(ctx, `
			update agent_runs
			set status='queued',updated_at=now()
			where id=$1 and status='running' and coalesce(
				deadline_at,(select absolute_deadline from agent_trees where id=agent_runs.tree_id)
			)>now() and exists(select 1 from agent_jobs where run_id=$1 and status='waiting')
		`, runID)
		if err != nil {
			return err
		}
		if runTag.RowsAffected() == 0 {
			continue
		}
		jobTag, err := tx.Exec(ctx, `
			update agent_jobs
			set status='queued',available_at=now(),updated_at=now()
			where run_id=$1 and status='waiting'
		`, runID)
		if err != nil {
			return err
		}
		if jobTag.RowsAffected() != 1 {
			return errors.New("Research Source waiter lost its Agent Job")
		}
		if _, err := tx.Exec(ctx, `select pg_notify('nano_agent_jobs',id) from agent_jobs where run_id=$1 and status='queued'`, runID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `select pg_notify('nano_agent_runs',$1)`, runID); err != nil {
			return err
		}
	}
	return nil
}

// ResearchSourceImportWait is how long a Research Attempt waits for Source
// imports it depends on. Ready Sources took p50 71 s and at most 282 s on the
// DeepResearch Bench runs of 2026-12; a healthy import finishes inside it,
// and running past it is reported, not skipped.
const ResearchSourceImportWait = 300 * time.Second

// researchSourceImportWaitVersion is the first research.executor whose
// Source actions and first report section wait for imports.
const researchSourceImportWaitVersion = 53

// researchSectionsWaitKey keys the root's one Run-wide wait before it writes
// report sections, so later writes do not wait again.
const researchSectionsWaitKey = "research_sections_import_wait"

type researchSourceImportWaitOutcome struct {
	// Imported is false when no Run in this tree imported the Source; the
	// action then behaves as before.
	Imported bool
	// Failed and ErrorCode report a terminal failure of the one Source.
	Failed    bool
	ErrorCode string
	// StillProcessing lists Sources still importing when the wait ran out.
	StillProcessing []string
}

// waitForResearchSourceImports parks the current Attempt while Sources this
// Research tree imported are not terminal: sourceID alone, or every import of
// the tree when sourceID is empty. The Attempt resumes when one of them
// becomes Ready or Failed (WakeResearchSourceImportWaitersInTx) or when the
// wait under waitKey passes ResearchSourceImportWait, and the action reruns
// and rechecks. Parking returns ErrLeaseLost, as wait_agent does: no result is
// checkpointed. Parallel siblings in the decision lose their uncommitted
// results and rerun too, which every parallel Research tool allows
// (CrashReplaySafe).
func waitForResearchSourceImports(ctx context.Context, pool *pgxpool.Pool, request ActionRequest, waitKey, sourceID string) (researchSourceImportWaitOutcome, error) {
	if pool == nil || request.Definition.Identity != "research.executor" || request.Definition.Version < researchSourceImportWaitVersion ||
		strings.TrimSpace(request.Attempt.RunID) == "" || strings.TrimSpace(waitKey) == "" {
		return researchSourceImportWaitOutcome{}, nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local role nano_worker`); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if sourceID == "" {
		// Only the root waits for the whole tree; a scout's notes do not.
		var root bool
		if err := tx.QueryRow(ctx, `select nano_research_root_run($1)=$1`, request.Attempt.RunID).Scan(&root); err != nil {
			return researchSourceImportWaitOutcome{}, err
		}
		if !root {
			return researchSourceImportWaitOutcome{}, tx.Commit(ctx)
		}
	}
	// Lock the Sources and jobs as Source workers do before terminalizing
	// them, so none can finish between this check and the wait rows becoming
	// visible to WakeResearchSourceImportWaitersInTx.
	rows, err := tx.Query(ctx, `
		select imported.source_id,source.state,job.status,coalesce(job.last_error_code,'')
		from research_source_imports imported
		join source_sources source on source.id=imported.source_id
		join source_processing_jobs job on job.id=imported.processing_job_id
		where nano_research_root_run(imported.run_id)=nano_research_root_run($1) and ($2='' or imported.source_id=$2)
		order by imported.source_id,job.id
		for update of source,job
	`, request.Attempt.RunID, sourceID)
	if err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	outcome := researchSourceImportWaitOutcome{}
	pending := make([]string, 0)
	seen := make(map[string]bool)
	for rows.Next() {
		var id, sourceState, jobStatus, errorCode string
		if err := rows.Scan(&id, &sourceState, &jobStatus, &errorCode); err != nil {
			rows.Close()
			return researchSourceImportWaitOutcome{}, err
		}
		outcome.Imported = true
		if seen[id] {
			continue
		}
		seen[id] = true
		if !researchSourceImportTerminal(sourceState, jobStatus) {
			pending = append(pending, id)
		} else if sourceID != "" && sourceState == "failed" {
			outcome.Failed, outcome.ErrorCode = true, errorCode
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if len(pending) == 0 {
		return outcome, tx.Commit(ctx)
	}
	// Every Source under one wait key shares the first deadline set for it.
	if _, err := tx.Exec(ctx, `
		insert into agent_source_import_waits(run_id,action_id,source_id,deadline_at)
		select $1,$2,pending.source_id,coalesce(
			(select min(deadline_at) from agent_source_import_waits where run_id=$1 and action_id=$2),
			now()+$4*interval '1 millisecond')
		from unnest($3::text[]) pending(source_id)
		on conflict(run_id,action_id,source_id) do nothing
	`, request.Attempt.RunID, waitKey, pending, ResearchSourceImportWait.Milliseconds()); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	var expired bool
	var deadline time.Time
	if err := tx.QueryRow(ctx, `select min(deadline_at)<=now(),min(deadline_at) from agent_source_import_waits where run_id=$1 and action_id=$2`,
		request.Attempt.RunID, waitKey).Scan(&expired, &deadline); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if expired {
		outcome.StillProcessing = pending
		slog.Warn("Research Source imports outlasted the wait", "run_id", request.Attempt.RunID, "wait_key", waitKey,
			"wait", ResearchSourceImportWait, "source_ids", pending)
		return outcome, tx.Commit(ctx)
	}
	if err := lockCheckpointAuthority(ctx, tx, request.Attempt); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	traceCtx := ctx
	if _, ok := TraceScopeFromContext(ctx); !ok {
		scope, err := NewTraceScope(DiscardTraceSink{})
		if err != nil {
			return researchSourceImportWaitOutcome{}, err
		}
		traceCtx = ContextWithTraceScope(ctx, scope)
		defer scope.Rollback()
	}
	if _, err := tx.Exec(ctx, `update agent_runs set status='queued',updated_at=now() where id=$1 and status='running'`, request.Attempt.RunID); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	tag, err := tx.Exec(ctx, `
		update agent_jobs
		set status='queued',available_at=$5,lease_token=null,lease_expires_at=null,updated_at=now()
		where id=$1 and run_id=$2 and status='running' and lease_token=$3::uuid and attempt_no=$4
	`, request.Attempt.JobID, request.Attempt.RunID, request.Attempt.LeaseToken, request.Attempt.AttemptNo, deadline)
	if err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if tag.RowsAffected() != 1 {
		return researchSourceImportWaitOutcome{}, ErrLeaseLost
	}
	if err := RecordAttemptWaitingInTx(traceCtx, tx, request.Attempt.RunID, request.Attempt.JobID, request.Attempt.AttemptNo); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return researchSourceImportWaitOutcome{}, err
	}
	if scope, ok := TraceScopeFromContext(ctx); ok {
		_ = scope.PublishAfterCommit(ctx)
	}
	return researchSourceImportWaitOutcome{}, ErrLeaseLost
}

// researchSourceImportResult answers an action whose one Source import failed
// or outlasted the wait, naming the real state instead of a generic refusal.
func researchSourceImportResult(outcome researchSourceImportWaitOutcome) (ActionResult, bool) {
	switch {
	case outcome.Failed:
		code := outcome.ErrorCode
		if code == "" {
			code = "unknown"
		}
		return ActionResult{Status: ActionDomainError, Error: &ActionError{
			Kind: "domain", Code: "source_import_failed",
			Message:    fmt.Sprintf("This Source's import failed (%s); it will never become searchable.", code),
			Suggestion: "Do not retry this Source. Use other Sources, or read an HTML version of the same document with read_url if one exists.",
		}}, true
	case len(outcome.StillProcessing) > 0:
		return ActionResult{Status: ActionDomainError, Error: &ActionError{
			Kind: "domain", Code: "source_import_still_processing",
			Message:    fmt.Sprintf("This Source was still being processed after waiting %s, longer than a healthy import takes.", ResearchSourceImportWait),
			Suggestion: "Do not poll it. Continue with other Sources, and name the gap if this Source matters to the report.",
		}}, true
	}
	return ActionResult{}, false
}

// researchSourceImportWaiter is implemented by Source action backends that
// can wait for a Source the Research tree is still importing.
type researchSourceImportWaiter interface {
	waitForResearchSourceImport(context.Context, ActionRequest, string) (ActionResult, bool, error)
}

// awaitResearchSourceImport waits for sourceID when backend can, and returns
// the action's answer when the import failed or outlasted the wait.
func awaitResearchSourceImport(ctx context.Context, backend any, request ActionRequest, sourceID string) (ActionResult, bool, error) {
	waiter, ok := backend.(researchSourceImportWaiter)
	if !ok || strings.TrimSpace(sourceID) == "" {
		return ActionResult{}, false, nil
	}
	return waiter.waitForResearchSourceImport(ctx, request, sourceID)
}

func waitForOneResearchSourceImport(ctx context.Context, pool *pgxpool.Pool, request ActionRequest, sourceID string) (ActionResult, bool, error) {
	outcome, err := waitForResearchSourceImports(ctx, pool, request, request.ActionID, sourceID)
	if err != nil {
		return ActionResult{}, false, err
	}
	result, answered := researchSourceImportResult(outcome)
	return result, answered, nil
}

func (s *SourceInspectionService) waitForResearchSourceImport(ctx context.Context, request ActionRequest, sourceID string) (ActionResult, bool, error) {
	return waitForOneResearchSourceImport(ctx, s.pool, request, sourceID)
}

func (s *EvidenceSearchService) waitForResearchSourceImport(ctx context.Context, request ActionRequest, sourceID string) (ActionResult, bool, error) {
	return waitForOneResearchSourceImport(ctx, s.pool, request, sourceID)
}
