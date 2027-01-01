// Command homelab-k3s-mcp serves the homelab k3s MCP endpoint over HTTP.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/admin"
	"github.com/dlddu/homelab-k3s-mcp/internal/approvalgate"
	"github.com/dlddu/homelab-k3s-mcp/internal/auth"
	"github.com/dlddu/homelab-k3s-mcp/internal/awsconfig"
	"github.com/dlddu/homelab-k3s-mcp/internal/drop"
	"github.com/dlddu/homelab-k3s-mcp/internal/eventlog"
	"github.com/dlddu/homelab-k3s-mcp/internal/github"
	"github.com/dlddu/homelab-k3s-mcp/internal/grafana"
	"github.com/dlddu/homelab-k3s-mcp/internal/k8s"
	"github.com/dlddu/homelab-k3s-mcp/internal/mcp"
	"github.com/dlddu/homelab-k3s-mcp/internal/metrics"
	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
	"github.com/dlddu/homelab-k3s-mcp/internal/telemetry"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
	"github.com/dlddu/homelab-k3s-mcp/internal/version"
)

func main() {
	initLogger()

	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "0.0.0.0:3000"
	}

	ctx := context.Background()

	shutdownTracing, err := telemetry.Setup(ctx, version.Name, version.Version)
	if err != nil {
		slog.Error("tracing setup failed; continuing without traces", "error", err)
	} else if telemetry.Enabled() {
		slog.Info("tracing enabled")
	}

	authCfg, err := auth.FromEnv(ctx)
	if err != nil {
		slog.Error("invalid auth config", "error", err)
		os.Exit(1)
	}
	if authCfg == nil {
		slog.Warn("MCP_AUTH_DISABLED is set: serving /mcp without authentication")
	} else {
		if err := authCfg.CheckToolScopes(mcp.ToolNames()); err != nil {
			slog.Error("invalid auth config", "error", err)
			os.Exit(1)
		}
		slog.Info("mcp authentication enabled",
			"api_keys", authCfg.APIKeyCount(),
			"oauth", authCfg.OAuthConfigured(),
			"github_oidc_rules", authCfg.GitHubOIDCRuleCount(),
		)
		if !authCfg.OAuthConfigured() {
			slog.Info("MCP_OAUTH_* not set: OAuth discovery disabled")
		}
	}

	if err := mcp.Validate(); err != nil {
		slog.Error("refusing to start", "error", err)
		os.Exit(1)
	}
	for tool, reason := range mcp.Exemptions() {
		slog.Warn("tool exercises a gated verb but runs outside the approval gate", "tool", tool, "reason", reason)
	}
	slog.Info("approval gate exercises these pairs before any verdict", "pairs", gatePairsText())

	k8sSvc := buildK8sService()
	ghSvc := buildGitHubService()
	awsSvc := buildAWSService(ctx)
	grafanaSvc := buildGrafanaService()
	osSvc, roleStore, adminHandler := buildOpenSearchService(ctx)
	sessionSvc := buildSessionPlatformService()
	pocketAideSvc := buildPocketAideService()
	dropSvc := buildDropService()
	gate, gatedKinds := buildGate()
	gateReader := buildGateReader(k8sSvc)
	gateCollectionReader := buildGateCollectionReader(k8sSvc)
	surface, sink := buildMetrics()
	if authCfg != nil {
		authCfg.RecordTo(sink)
	}

	app := server.App(authCfg, k8sSvc, ghSvc, awsSvc, grafanaSvc, osSvc, sessionSvc,
		mcp.WithGate(gate, gatedKinds), mcp.WithGateReader(gateReader),
		mcp.WithGateCollectionReader(gateCollectionReader), mcp.WithEventSink(sink),
		mcp.WithPocketAide(pocketAideSvc), mcp.WithDrop(dropSvc), mcp.WithSQL(osSvc), mcp.WithRoles(roleStore))
	srv := &http.Server{
		Addr:    addr,
		Handler: telemetry.Handler(app, "/healthz", "/readyz"),
	}
	metricsSrv := buildMetricsServer(surface)
	adminSrv := buildAdminServer(adminHandler)

	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("homelab-k3s-mcp listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()
	if metricsSrv != nil {
		go func() {
			slog.Info("metrics listening", "addr", metricsSrv.Addr)
			// Not os.Exit, unlike the MCP listener above (prd-metrics AC5).
			if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics listener failed; the exposition is off, /mcp is unaffected", "error", err)
			}
		}()
	}
	if adminSrv != nil {
		go func() {
			slog.Info("admin listening", "addr", adminSrv.Addr)
			if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("admin listener failed; the admin page is off, /mcp is unaffected", "error", err)
			}
		}()
	}

	if live, ok := gate.(*approvalgate.Client); ok {
		if store, ok := roleStore.(*roles.Store); ok && store != nil {
			go settleRoleChanges(shutdownCtx, store, live, durationEnv("ROLE_CHANGE_POLL_SECONDS", 30*time.Second))
		}
	}

	<-shutdownCtx.Done()
	slog.Info("shutdown signal received")

	timeoutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(timeoutCtx); err != nil {
		slog.Error("graceful shutdown failed", "error", err)
	}
	if metricsSrv != nil {
		_ = metricsSrv.Shutdown(timeoutCtx)
	}
	if adminSrv != nil {
		_ = adminSrv.Shutdown(timeoutCtx)
	}
	if err := shutdownTracing(timeoutCtx); err != nil {
		slog.Error("tracing shutdown failed", "error", err)
	}
}

// buildMetrics hangs the counters on the log line first, so a metrics failure
// could never cost a record.
func buildMetrics() (*metrics.Metrics, eventlog.Sink) {
	surface, err := metrics.New(mcp.ToolNames())
	if err != nil {
		slog.Error("refusing to start", "error", err)
		os.Exit(1)
	}
	return surface, eventlog.Fanout{eventlog.Log{}, surface}
}

func buildMetricsServer(surface *metrics.Metrics) *http.Server {
	if disabled := os.Getenv("METRICS_DISABLED"); disabled == "1" || disabled == "true" {
		slog.Warn("METRICS_DISABLED is set: metrics are counted but not exposed")
		return nil
	}
	addr := os.Getenv("METRICS_LISTEN_ADDR")
	if addr == "" {
		addr = "0.0.0.0:9090"
	}
	return &http.Server{Addr: addr, Handler: server.MetricsApp(surface.Handler())}
}

func initLogger() {
	level := slog.LevelInfo
	if lv := os.Getenv("LOG_LEVEL"); lv != "" {
		_ = level.UnmarshalText([]byte(strings.ToLower(lv)))
	}
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))
}

func buildK8sService() k8s.Service {
	if disabled := os.Getenv("MCP_K8S_DISABLED"); disabled == "1" || disabled == "true" {
		slog.Warn("MCP_K8S_DISABLED is set: kubernetes tools will return errors")
		return k8s.NewUnavailable("kubernetes integration is disabled")
	}
	svc, err := k8s.New()
	if err != nil {
		slog.Error("failed to initialize kubernetes client; tools will return errors", "error", err)
		return k8s.NewUnavailable(err.Error())
	}
	return svc
}

func buildGitHubService() github.Service {
	client, err := github.FromEnv()
	if err != nil {
		slog.Error("failed to initialize github app client; tool will return errors", "error", err)
		return github.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("GITHUB_APP_CLIENT_ID not set: github_app_installation_token tool will return errors")
		return github.NewUnavailable("")
	}
	slog.Info("github app credentials loaded")
	return client
}

func buildAWSService(ctx context.Context) awsconfig.Service {
	client, err := awsconfig.FromEnv(ctx)
	if err != nil {
		slog.Error("failed to initialize aws config client; tool will return errors", "error", err)
		return awsconfig.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("AWS_CONFIG_S3_BUCKET not set: aws_config_get tool will return errors")
		return awsconfig.NewUnavailable("")
	}
	slog.Info("aws config integration loaded")
	return client
}

// buildOpenSearchService also returns the role store and the admin page's
// handler, nil when there are no tenants to keep them in.
func buildOpenSearchService(ctx context.Context) (openSearchBackend, mcp.RoleStore, http.Handler) {
	client, err := opensearch.FromEnv(ctx)
	if err != nil {
		slog.Error("failed to initialize opensearch client; tools will return errors", "error", err)
		return opensearch.NewUnavailable(err.Error()), nil, nil
	}
	if client == nil {
		slog.Warn("OPENSEARCH_ENDPOINT not set: opensearch_*, db_* and role_* tools will return errors")
		return opensearch.NewUnavailable(""), nil, nil
	}
	slog.Info("opensearch integration loaded", "auth", client.AuthMode(), "tenancy", client.Tenanted())
	if !client.Tenanted() {
		slog.Warn("OPENSEARCH_TENANCY is off: every caller shares one set of documents, and role_* tools will return errors")
		return client, nil, nil
	}
	registry := tenancy.NewRegistry(client)
	roleStore := roles.NewStore(client)
	return tenancy.NewBackend(client, registry), roleStore, admin.Handler(registry, client, roleStore, mcp.Tools())
}

func buildAdminServer(handler http.Handler) *http.Server {
	addr := os.Getenv("ADMIN_LISTEN_ADDR")
	if addr == "" || handler == nil {
		slog.Info("admin page is off", "listen_addr", addr)
		return nil
	}
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
}

type openSearchBackend interface {
	opensearch.Service
	opensearch.SQLService
}

func buildSessionPlatformService() sessionplatform.Service {
	client, err := sessionplatform.FromEnv()
	if err != nil {
		slog.Error("failed to initialize session platform client; tool will return errors", "error", err)
		return sessionplatform.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("SESSION_PLATFORM_ENDPOINT not set: session_create, session_list, session_read, session_write, session_delete, session_recover, session_archive and session_restore tools will return errors")
		return sessionplatform.NewUnavailable("")
	}
	slog.Info("session platform integration loaded")
	return client
}

func buildPocketAideService() pocketaide.Service {
	client, err := pocketaide.FromEnv()
	if err != nil {
		slog.Error("failed to initialize pocket-aide client; pocket_aide_notification_send and github_commit_status_request will return errors", "error", err)
		return pocketaide.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("APPROVAL_GATE_URL not set: pocket_aide_notification_send and github_commit_status_request tools will return errors")
		return pocketaide.NewUnavailable("")
	}
	slog.Info("pocket-aide notifications enabled")
	return client
}

func buildDropService() drop.Service {
	client, err := drop.FromEnv()
	if err != nil {
		slog.Error("failed to initialize drop client; drop_token_issue will return errors", "error", err)
		return drop.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("DROP_URL not set: drop_token_issue will return errors")
		return drop.NewUnavailable("")
	}
	slog.Info("drop token exchange enabled")
	return client
}

func buildGate() (approvalgate.Gate, []string) {
	cfg, err := approvalgate.FromEnv()
	if err != nil {
		slog.Error("invalid approval gate config; gated calls will be refused", "error", err)
		return approvalgate.NewUnavailable(err), nil
	}
	if cfg == nil {
		slog.Warn("APPROVAL_GATE_URL not set: gated calls will be refused")
		return approvalgate.NewUnavailable(nil), nil
	}
	slog.Info("approval gate enabled",
		"timeout", cfg.Timeout,
		"poll_interval", cfg.PollInterval,
		"gated_kinds", cfg.GatedKinds,
		"url", cfg.BaseURL,
	)
	return approvalgate.New(*cfg, version.Name), cfg.GatedKinds
}

// One object satisfies both interfaces when the client is up; why they are two
// interfaces is on k8s.TargetReader.
func buildGateReader(svc k8s.Service) k8s.TargetReader {
	reader, ok := svc.(k8s.TargetReader)
	if !ok {
		slog.Warn("no kubernetes client for the approval gate to read targets with: gated calls will be refused")
		return k8s.NewUnavailableTargetReader("kubernetes integration is unavailable")
	}
	return reader
}

func buildGateCollectionReader(svc k8s.Service) k8s.CollectionTargetReader {
	reader, ok := svc.(k8s.CollectionTargetReader)
	if !ok {
		slog.Warn("no kubernetes client for the approval gate to read a selection with: collection deletes will be refused")
		return k8s.NewUnavailableTargetReader("kubernetes integration is unavailable")
	}
	return reader
}

func gatePairsText() string {
	pairs := mcp.GatePairs()
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.String())
	}
	return strings.Join(parts, ", ")
}

func buildGrafanaService() grafana.Service {
	client, err := grafana.FromEnv()
	if err != nil {
		slog.Error("failed to initialize grafana cloud client; tool will return errors", "error", err)
		return grafana.NewUnavailable(err.Error())
	}
	if client == nil {
		slog.Warn("GRAFANA_ISSUER_TOKEN not set: grafana_token tool will return errors")
		return grafana.NewUnavailable("")
	}
	slog.Info("grafana cloud integration loaded")
	return client
}

// settleRoleChanges applies role change proposals once the owner approves them
// in PocketAide (prd-roles AC7). Nobody has to call anything after approving.
func settleRoleChanges(ctx context.Context, store *roles.Store, approvals roles.Approvals, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		round, cancel := context.WithTimeout(ctx, every+time.Minute)
		for _, err := range store.SettleChanges(round, approvals) {
			slog.Warn("role change proposal not settled; trying again next round", "error", err)
		}
		cancel()
	}
}

// durationEnv reads a whole number of seconds, falling back when unset or
// not a positive number.
func durationEnv(key string, fallback time.Duration) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || seconds <= 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}
