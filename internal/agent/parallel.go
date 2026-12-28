package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
)

// toolOutcome is one dispatched call's audit record plus the
// model-facing observation derived from it.
type toolOutcome struct {
	callID      string
	rec         ToolCallRecord
	observation string
	hadError    bool
}

// execOne runs a single tool call and shapes its record/observation.
// A panicking tool becomes an error observation instead of crashing
// the run — under parallel dispatch a goroutine panic is not
// recoverable by the caller, so this guard is load-bearing there and
// harmless (and strictly safer) on the sequential path.
func (a *Agent) execOne(tctx tools.ToolContext, call brain.ToolCall) (outcome toolOutcome) {
	rec := ToolCallRecord{
		Name:      call.Name,
		Arguments: truncate(string(call.Arguments), 1000),
		StartedAt: time.Now().UTC(),
	}
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			rec.DurationMs = time.Since(start).Milliseconds()
			rec.Error = security.RedactSecrets(fmt.Sprintf("tool panicked: %v", r))
			outcome = toolOutcome{
				callID:      call.ID,
				rec:         rec,
				observation: fmt.Sprintf("ERROR calling %s: tool panicked: %v", call.Name, r),
				hadError:    true,
			}
		}
	}()

	var output string
	var callErr error
	if a.Tools == nil {
		callErr = fmt.Errorf("agent: no tools registered")
	} else {
		output, callErr = a.Tools.Dispatch(tctx, call)
	}
	rec.DurationMs = time.Since(start).Milliseconds()
	a.emit("tool_call", fmt.Sprintf("%s %s", call.Name, truncate(string(call.Arguments), 300)))

	if callErr != nil {
		rec.Error = security.RedactSecrets(callErr.Error())
		observation := fmt.Sprintf("ERROR calling %s: %s", call.Name, callErr.Error())
		a.emit("tool_result", observation)
		return toolOutcome{callID: call.ID, rec: rec, observation: observation, hadError: true}
	}
	rec.Result = truncate(output, 1000)
	a.emit("tool_result", truncate(output, 300))
	return toolOutcome{callID: call.ID, rec: rec, observation: output}
}

// pathLockKey identifies calls that must not overlap: read/write/edit
// calls touching the same workspace path chain in call order, so a
// later write never overtakes an earlier one and a read never races a
// write from the same batch. All other calls are independent by
// construction under the batching contract (see dispatchBatch).
func pathLockKey(call brain.ToolCall) string {
	switch call.Name {
	case "read_file", "write_file", "edit_file":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err == nil && strings.TrimSpace(args.Path) != "" {
			return args.Path
		}
	}
	return ""
}

// dispatchBatch executes one response's tool calls (ADR-015). With
// ParallelTools <= 1 (or a single call) it is exactly sequential.
// Otherwise calls run concurrently, bounded by ParallelTools workers,
// except same-path calls which chain in call order. Outcomes are
// returned in call order regardless of completion order, so the
// conversation history the model sees is deterministic.
//
// Batching contract: calls in one response are assumed independent by
// the caller (the model). A call that depends on an earlier call's
// result belongs in the next iteration — the loop has never promised
// intra-batch sequencing beyond result ordering and same-path chains.
func (a *Agent) dispatchBatch(tctx tools.ToolContext, calls []brain.ToolCall) []toolOutcome {
	outcomes := make([]toolOutcome, len(calls))
	if a.ParallelTools <= 1 || len(calls) <= 1 {
		for i, call := range calls {
			outcomes[i] = a.execOne(tctx, call)
		}
		return outcomes
	}
	workers := a.ParallelTools
	if workers > len(calls) {
		workers = len(calls)
	}

	// Per-path chains in call order: each same-path call waits for the
	// previous one. Waits happen BEFORE semaphore acquisition, so a
	// waiting goroutine never holds a worker slot — no deadlock.
	waits := make([]chan struct{}, len(calls))
	dones := make([]chan struct{}, len(calls))
	chains := make(map[string]chan struct{})
	for i, call := range calls {
		dones[i] = make(chan struct{})
		if key := pathLockKey(call); key != "" {
			waits[i] = chains[key]
			chains[key] = dones[i]
		}
	}

	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Add(1)
		go func(idx int, call brain.ToolCall) {
			defer wg.Done()
			defer close(dones[idx])
			if waits[idx] != nil {
				<-waits[idx]
			}
			sem <- struct{}{}
			outcomes[idx] = a.execOne(tctx, call)
			<-sem
		}(i, call)
	}
	wg.Wait()
	return outcomes
}
