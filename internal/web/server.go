package web

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

type ServerDeps struct {
	Temporal         client.Client
	Config           temporalcfg.Config
	Security         temporalcfg.DataSecurity
	CodecServer      CodecServerConfig
	DefaultModel     string
	StaticDir        string
	SessionSecret    string
	TrustProxyHeader bool
	ShutdownCtx      context.Context
	Logger           *slog.Logger
}

type Server struct {
	deps       ServerDeps
	sessions   *sessionManager
	queueScope string
	mux        *http.ServeMux
}

func NewServer(deps ServerDeps) *Server {
	if deps.Logger == nil {
		deps.Logger = temporalcfg.NewLogger()
	}
	if deps.ShutdownCtx == nil {
		deps.ShutdownCtx = context.Background()
	}
	if deps.Security.DataConverter == nil {
		deps.Security.DataConverter = converter.GetDefaultDataConverter()
	}
	if deps.Security.FailureConverter == nil {
		deps.Security.FailureConverter = temporal.GetDefaultFailureConverter()
	}
	s := &Server{
		deps:       deps,
		sessions:   newSessionManager(deps.SessionSecret, deps.TrustProxyHeader),
		queueScope: temporalcfg.QueueScope(deps.Config.TaskQueue),
		mux:        http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) dataConverter() converter.DataConverter {
	if s.deps.Security.DataConverter != nil {
		return s.deps.Security.DataConverter
	}
	return converter.GetDefaultDataConverter()
}

func (s *Server) failureConverter() converter.FailureConverter {
	if s.deps.Security.FailureConverter != nil {
		return s.deps.Security.FailureConverter
	}
	return temporal.GetDefaultFailureConverter()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/state", s.handleGetState)
	s.mux.HandleFunc("GET /api/events", s.handleSSE)
	s.mux.HandleFunc("POST /api/inquiries", s.handleCreateInquiry)
	s.mux.HandleFunc("POST /api/inquiries/{id}/approval", s.handleApproveRelease)
	s.mux.HandleFunc("POST /api/faults", s.handleSetFaults)
	s.mux.HandleFunc("POST /api/reset", s.handleReset)
	if s.deps.Security.Codec != nil || len(s.deps.Security.ExternalStorage.Drivers) > 0 {
		codecHandler, err := newCodecHandler(s.deps.Security, s.deps.CodecServer, s.deps.Logger)
		if err != nil {
			s.deps.Logger.Error("failed to initialize codec server handler", "error", err)
		} else {
			s.mux.Handle("/codec/", http.StripPrefix("/codec", codecHandler))
		}
	}
	s.mux.Handle("/", s.spaHandler())
}

// spaHandler serves built SPA assets from disk via os.DirFS and falls back to
// index.html for client-side routes without embedding assets into the Go binary.
func (s *Server) spaHandler() http.Handler {
	dir := strings.TrimSpace(s.deps.StaticDir)
	if dir == "" {
		dir = "/srv/web"
	}
	dirFS := os.DirFS(dir)
	fileServer := http.FileServerFS(dirFS)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/codec/") {
			writeProblem(w, http.StatusNotFound, "not_found", "Endpoint not found", "Unknown API route.")
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if info, err := fs.Stat(dirFS, clean); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "assets/") || strings.HasPrefix(clean, "fonts/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		data, err := fs.ReadFile(dirFS, "index.html")
		if err != nil {
			writeProblem(w, http.StatusServiceUnavailable, "frontend_unavailable", "Frontend assets unavailable", "Static SPA directory is missing index.html.")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})
}

type problemDetail struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeProblem(w http.ResponseWriter, status int, kind, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problemDetail{
		Type:   "https://temporal.io/problems/" + kind,
		Title:  title,
		Status: status,
		Detail: detail,
	})
}
