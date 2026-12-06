package faults

import (
	"context"
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
)

// CheckServiceOutage inspects the caller session's fault-control Memo via
// DescribeWorkflowExecution (0 billable Actions). Returning a retryable
// ApplicationError triggers Temporal's native Activity RetryPolicy.
func CheckServiceOutage(ctx context.Context, tc client.Client, dc converter.DataConverter, service string) error {
	if tc == nil {
		return nil
	}
	info := activity.GetInfo(ctx)
	faultsID := domain.FaultsWorkflowIDFromInquiry(info.WorkflowExecution.ID)
	if faultsID == "" {
		return nil
	}

	state, err := ReadFaultState(ctx, tc, dc, faultsID)
	if err != nil {
		return nil
	}

	switch service {
	case domain.ServiceAWSRights:
		if state.AWSRightsOffline {
			return temporal.NewApplicationError(
				fmt.Sprintf("503 Service Unavailable: AWS Rights Registry unreachable (attempt %d)", info.Attempt),
				"DownstreamServiceUnavailable",
			)
		}
	case domain.ServiceGCPAudience:
		if state.GCPAudienceOffline {
			return temporal.NewApplicationError(
				fmt.Sprintf("503 Service Unavailable: GCP Audience Analytics unreachable (attempt %d)", info.Attempt),
				"DownstreamServiceUnavailable",
			)
		}
	}
	return nil
}

// ReadFaultState returns the active fault toggles for faultsWorkflowID using
// DescribeWorkflowExecution. A missing or closed control Workflow means all
// downstream services are online.
func ReadFaultState(ctx context.Context, tc client.Client, dc converter.DataConverter, faultsWorkflowID string) (domain.FaultState, error) {
	if tc == nil || faultsWorkflowID == "" {
		return domain.FaultState{}, nil
	}
	if dc == nil {
		dc = converter.GetDefaultDataConverter()
	}
	desc, err := tc.DescribeWorkflowExecution(ctx, faultsWorkflowID, "")
	if err != nil {
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			return domain.FaultState{}, nil
		}
		return domain.FaultState{}, err
	}
	if desc.GetWorkflowExecutionInfo().GetStatus() != enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING {
		return domain.FaultState{}, nil
	}
	fields := desc.GetWorkflowExecutionInfo().GetMemo().GetFields()
	payload, ok := fields[domain.FaultsMemoKey]
	if !ok || payload == nil {
		return domain.FaultState{}, nil
	}
	var state domain.FaultState
	if err := dc.FromPayload(payload, &state); err != nil {
		return domain.FaultState{}, err
	}
	return state, nil
}
