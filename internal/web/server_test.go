package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/web"
)

type fakeTemporal struct {
	client.Client
	startedID string
}

type fakeRun struct {
	client.WorkflowRun
	id    string
	runID string
}

func (r fakeRun) GetID() string    { return r.id }
func (r fakeRun) GetRunID() string { return r.runID }

func (f *fakeTemporal) ExecuteWorkflow(_ context.Context, opts client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) {
	f.startedID = opts.ID
	return fakeRun{id: opts.ID, runID: "run-1"}, nil
}

func (f *fakeTemporal) ListWorkflow(_ context.Context, _ *workflowservice.ListWorkflowExecutionsRequest) (*workflowservice.ListWorkflowExecutionsResponse, error) {
	return &workflowservice.ListWorkflowExecutionsResponse{}, nil
}

func (f *fakeTemporal) DescribeWorkflowExecution(_ context.Context, _, _ string) (*workflowservice.DescribeWorkflowExecutionResponse, error) {
	return &workflowservice.DescribeWorkflowExecutionResponse{}, nil
}

func TestSessionIsolationAndHealthz(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><div id=app></div>"), 0o600); err != nil {
		t.Fatal(err)
	}

	ft := &fakeTemporal{}
	srv := web.NewServer(web.ServerDeps{
		Temporal:      ft,
		Config:        temporalcfg.Config{Namespace: "default", TaskQueue: "agent-across-clouds", GCPTaskQueue: "agent-across-clouds-gcp", UIURL: "http://localhost:8233"},
		StaticDir:     dir,
		SessionSecret: "test-secret",
	})

	// Health check returns 200 OK.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}

	// Browser A creates an inquiry.
	body := bytes.NewBufferString(`{"prompt":"Evaluate Starfall Protocol in DE"}`)
	reqA := httptest.NewRequest(http.MethodPost, "/api/inquiries", body)
	recA := httptest.NewRecorder()
	srv.ServeHTTP(recA, reqA)
	if recA.Code != http.StatusCreated {
		t.Fatalf("expected 201 on POST /api/inquiries, got %d: %s", recA.Code, recA.Body.String())
	}
	var created web.InquiryView
	if err := json.Unmarshal(recA.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created inquiry: %v", err)
	}
	if !strings.Contains(created.TemporalUIURL, "/namespaces/default/workflows/") {
		t.Fatalf("unexpected temporal UI url: %q", created.TemporalUIURL)
	}

	// Browser B (no cookie) cannot approve Browser A's inquiry.
	reqB := httptest.NewRequest(http.MethodPost, "/api/inquiries/"+created.ID+"/approval", bytes.NewBufferString(`{"approved":true}`))
	recB := httptest.NewRecorder()
	srv.ServeHTTP(recB, reqB)
	if recB.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when another browser tries to approve inquiry, got %d", recB.Code)
	}
	if ct := recB.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected application/problem+json, got %q", ct)
	}

	// SPA fallback serves index.html for client routes.
	recSPA := httptest.NewRecorder()
	srv.ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/inquiries/123", nil))
	if recSPA.Code != http.StatusOK || !strings.Contains(recSPA.Body.String(), "id=app") {
		t.Fatalf("expected SPA index.html fallback, got %d %q", recSPA.Code, recSPA.Body.String())
	}
}
