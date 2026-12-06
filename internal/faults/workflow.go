package faults

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
)

// IdleTTL automatically clears abandoned outage toggles so injected failures
// cannot keep generating retry Actions indefinitely on Temporal Cloud.
const IdleTTL = 5 * time.Minute

// SessionFaultsWorkflow holds a browser session's active downstream outage
// toggles in its Workflow Memo. Activities read that Memo with zero-Action
// DescribeWorkflowExecution, avoiding cross-cloud network plumbing and keeping
// demo fault state out of ReleaseInquiryWorkflow.
func SessionFaultsWorkflow(ctx workflow.Context, initial domain.FaultState) error {
	state := initial
	state.UpdatedAt = workflow.Now(ctx)
	if err := upsertFaultMemo(ctx, state); err != nil {
		return err
	}

	setCh := workflow.GetSignalChannel(ctx, domain.SignalSetFaults)
	clearCh := workflow.GetSignalChannel(ctx, domain.SignalClearFaults)

	for {
		timerCtx, cancelTimer := workflow.WithCancel(ctx)
		idleTimer := workflow.NewTimer(timerCtx, IdleTTL)
		expired := false
		cleared := false

		sel := workflow.NewSelector(ctx)
		sel.AddReceive(setCh, func(c workflow.ReceiveChannel, _ bool) {
			var next domain.FaultState
			c.Receive(ctx, &next)
			cancelTimer()
			state.AWSRightsOffline = next.AWSRightsOffline
			state.GCPAudienceOffline = next.GCPAudienceOffline
			state.UpdatedAt = workflow.Now(ctx)
		})
		sel.AddReceive(clearCh, func(c workflow.ReceiveChannel, _ bool) {
			var ignored struct{}
			c.Receive(ctx, &ignored)
			cancelTimer()
			cleared = true
		})
		sel.AddFuture(idleTimer, func(workflow.Future) {
			expired = true
		})
		sel.Select(ctx)

		if cleared || expired || (!state.AWSRightsOffline && !state.GCPAudienceOffline) {
			state.AWSRightsOffline = false
			state.GCPAudienceOffline = false
			state.UpdatedAt = workflow.Now(ctx)
			_ = upsertFaultMemo(ctx, state)
			return nil
		}
		if err := upsertFaultMemo(ctx, state); err != nil {
			return err
		}
	}
}

func upsertFaultMemo(ctx workflow.Context, state domain.FaultState) error {
	return workflow.UpsertMemo(ctx, map[string]any{
		domain.FaultsMemoKey: state,
	})
}
