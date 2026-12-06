package agent_test

import (
	"context"
	"testing"
	"time"

	"go.temporal.io/googleadk"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/adk/v2/model"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/agent"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/awstools"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/gcptools"
)

func TestReleaseInquiryWorkflow_ApproveAcrossClouds(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()

	awsActs := &awstools.Activities{}
	gcpActs := &gcptools.Activities{}

	env.RegisterWorkflow(agent.ReleaseInquiryWorkflow)
	env.RegisterActivityWithOptions(awsActs.GetTitleAssets, activity.RegisterOptions{Name: awstools.ActivityGetTitleAssets})
	env.RegisterActivityWithOptions(awsActs.CheckTerritoryRights, activity.RegisterOptions{Name: awstools.ActivityCheckTerritoryRights})
	env.RegisterActivityWithOptions(awsActs.ScheduleTerritoryRelease, activity.RegisterOptions{Name: awstools.ActivityScheduleRelease})
	env.RegisterActivityWithOptions(gcpActs.GetAudienceDemand, activity.RegisterOptions{Name: gcptools.ActivityGetAudienceDemand})
	env.RegisterActivityWithOptions(gcpActs.GetComparablePerformance, activity.RegisterOptions{Name: gcptools.ActivityGetComparablePerformance})

	modelName, factory := agent.NewModelFactory(func(k string) string {
		if k == "DEMO_STUB_LLM" {
			return "true"
		}
		return ""
	}, nil)

	adkActs, err := googleadk.NewActivities(googleadk.Config{
		Models: map[string]googleadk.ModelFactory{modelName: factory},
	})
	if err != nil {
		t.Fatalf("NewActivities: %v", err)
	}
	adkActs.Register(env)

	var seenGCPQueue string
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, _ converter.EncodedValues) {
		if info.ActivityType.Name == gcptools.ActivityGetAudienceDemand {
			seenGCPQueue = info.TaskQueue
		}
	})

	// Approve once the agent pauses on schedule_territory_release.
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow(domain.UpdateApproveRelease, "approve-1", &testsuite.TestUpdateCallback{
			OnAccept: func() {},
			OnReject: func(err error) { t.Errorf("approval rejected unexpectedly: %v", err) },
			OnComplete: func(_ any, err error) {
				if err != nil {
					t.Errorf("approval failed: %v", err)
				}
			},
		}, domain.ApprovalDecision{Approved: true, OperatorNote: "Ship DE as planned"})
	}, 2*time.Second)

	env.ExecuteWorkflow(agent.ReleaseInquiryWorkflow, domain.ReleaseInquiryInput{
		Prompt:       domain.Presets[0].Prompt,
		Model:        modelName,
		GCPTaskQueue: "agent-across-clouds-gcp",
	})

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow failed: %v", err)
	}

	var res domain.InquiryMemo
	if err := env.GetWorkflowResult(&res); err != nil {
		t.Fatalf("GetWorkflowResult: %v", err)
	}
	if res.Status != domain.StatusCompleted {
		t.Fatalf("expected status completed, got %q", res.Status)
	}
	if res.ScheduledRelease == nil {
		t.Fatal("expected ScheduledRelease after approval")
	}
	if len(res.ScheduledRelease.Territories) != 1 || res.ScheduledRelease.Territories[0] != "DE" {
		t.Fatalf("expected only cleared territory DE scheduled, got %v", res.ScheduledRelease.Territories)
	}
	if seenGCPQueue != "agent-across-clouds-gcp" {
		t.Fatalf("expected GCP activity on agent-across-clouds-gcp, got %q", seenGCPQueue)
	}
	if res.FinalBrief == "" {
		t.Fatal("expected non-empty FinalBrief")
	}
	llmSteps := 0
	for _, step := range res.Steps {
		if step.Status == "running" {
			t.Errorf("step %s (%s) remained in running state after workflow completion", step.ID, step.ToolName)
		}
		if step.Kind == "llm" {
			llmSteps++
		}
	}
	if llmSteps == 0 {
		t.Fatal("expected LLM reasoning steps recorded in InquiryMemo")
	}
}

func TestReleaseInquiryWorkflow_RejectHoldsRelease(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()

	awsActs := &awstools.Activities{}
	gcpActs := &gcptools.Activities{}

	env.RegisterWorkflow(agent.ReleaseInquiryWorkflow)
	env.RegisterActivityWithOptions(awsActs.GetTitleAssets, activity.RegisterOptions{Name: awstools.ActivityGetTitleAssets})
	env.RegisterActivityWithOptions(awsActs.CheckTerritoryRights, activity.RegisterOptions{Name: awstools.ActivityCheckTerritoryRights})
	env.RegisterActivityWithOptions(awsActs.ScheduleTerritoryRelease, activity.RegisterOptions{Name: awstools.ActivityScheduleRelease})
	env.RegisterActivityWithOptions(gcpActs.GetAudienceDemand, activity.RegisterOptions{Name: gcptools.ActivityGetAudienceDemand})
	env.RegisterActivityWithOptions(gcpActs.GetComparablePerformance, activity.RegisterOptions{Name: gcptools.ActivityGetComparablePerformance})

	modelName, factory := agent.NewModelFactory(func(k string) string {
		if k == "DEMO_STUB_LLM" {
			return "true"
		}
		return ""
	}, nil)
	var _ model.LLM // ensure model package stays verified in test build

	adkActs, err := googleadk.NewActivities(googleadk.Config{
		Models: map[string]googleadk.ModelFactory{modelName: factory},
	})
	if err != nil {
		t.Fatalf("NewActivities: %v", err)
	}
	adkActs.Register(env)

	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow(domain.UpdateApproveRelease, "reject-1", &testsuite.TestUpdateCallback{
			OnAccept:   func() {},
			OnReject:   func(err error) { t.Errorf("reject update rejected unexpectedly: %v", err) },
			OnComplete: func(_ any, err error) {
				if err != nil {
					t.Errorf("reject update failed: %v", err)
				}
			},
		}, domain.ApprovalDecision{Approved: false, OperatorNote: "Wait for JP clearance"})
	}, 2*time.Second)

	env.ExecuteWorkflow(agent.ReleaseInquiryWorkflow, domain.ReleaseInquiryInput{
		Prompt: domain.Presets[0].Prompt,
		Model:  modelName,
	})

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow failed: %v", err)
	}
	var res domain.InquiryMemo
	if err := env.GetWorkflowResult(&res); err != nil {
		t.Fatalf("GetWorkflowResult: %v", err)
	}
	if res.Status != domain.StatusCompleted {
		t.Fatalf("expected status completed after rejection, got %q", res.Status)
	}
	if res.ScheduledRelease != nil {
		t.Fatalf("expected no ScheduledRelease when rejected, got %+v", res.ScheduledRelease)
	}
}
