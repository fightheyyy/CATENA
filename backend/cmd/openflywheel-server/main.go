package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/fightheyyy/OpenFlywheel/internal/control"
)

func main() {
	if err := run(); err != nil {
		slog.Error("openflywheel-server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	address := env("OPENFLYWHEEL_SERVER_ADDR", "127.0.0.1:8787")
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return errors.New("OPENFLYWHEEL_SERVER_ADDR must use an IP address")
	}
	redirectURL := os.Getenv("OPENFLYWHEEL_GITHUB_REDIRECT_URL")
	githubClientID := os.Getenv("OPENFLYWHEEL_GITHUB_CLIENT_ID")
	githubClientSecret := os.Getenv("OPENFLYWHEEL_GITHUB_CLIENT_SECRET")
	gatewaySecret := os.Getenv("OPENFLYWHEEL_GATEWAY_SECRET")
	apiTokenEncryptionKey := os.Getenv("OPENFLYWHEEL_API_TOKEN_ENCRYPTION_KEY")
	if err := validateBinding(
		ip,
		os.Getenv("OPENFLYWHEEL_ALLOW_REMOTE") == "1",
		os.Getenv("OPENFLYWHEEL_INTERNAL_MODE") == "1",
		gatewaySecret,
		githubClientID,
		githubClientSecret,
		redirectURL,
	); err != nil {
		return err
	}
	databaseURL := os.Getenv("OPENFLYWHEEL_DATABASE_URL")
	if databaseURL == "" {
		return errors.New("OPENFLYWHEEL_DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := control.OpenPostgres(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	var traceStore control.TraceStore
	var traceIngress control.TraceSink
	if clickHouseDSN := os.Getenv("OPENFLYWHEEL_CLICKHOUSE_DSN"); clickHouseDSN != "" {
		var clickHouse *control.ClickHouseTraceStore
		// Existing deployments must explicitly opt in after real-trace parity.
		switch env("OPENFLYWHEEL_TRACE_BACKEND", "legacy") {
		case "otel":
			clickHouse, err = control.OpenOTelTraceStore(ctx, clickHouseDSN)
		case "legacy": // Read rollback only; never ALTER or drop the old table.
			clickHouse, err = control.OpenLegacyTraceReader(ctx, clickHouseDSN)
		default:
			return errors.New("OPENFLYWHEEL_TRACE_BACKEND must be otel or legacy")
		}
		if err != nil {
			return err
		}
		defer func() { _ = clickHouse.Close() }()
		traceStore = clickHouse
	}
	if endpoint := os.Getenv("OPENFLYWHEEL_COLLECTOR_URL"); endpoint != "" {
		traceIngress, err = control.NewCollectorTraceSink(endpoint)
		if err != nil {
			return err
		}
	} else if traceStore != nil {
		return errors.New("OPENFLYWHEEL_COLLECTOR_URL is required for Trace ingestion")
	}
	turnTimeout, err := time.ParseDuration(env("OPENFLYWHEEL_ENGINE_REQUEST_TIMEOUT", "20m"))
	if err != nil {
		return fmt.Errorf("OPENFLYWHEEL_ENGINE_REQUEST_TIMEOUT: %w", err)
	}
	analysisRuntime, err := control.NewEngineClient(control.EngineConfig{
		URL:            os.Getenv("OPENFLYWHEEL_ENGINE_URL"),
		Token:          os.Getenv("OPENFLYWHEEL_ENGINE_TOKEN"),
		ProbeTimeout:   8 * time.Second,
		RequestTimeout: turnTimeout,
	})
	if err != nil {
		return err
	}
	workerConfig, err := control.AnalysisWorkerConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	ingestConfig, err := control.TraceIngestConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	sandboxConfig, err := control.SandboxConfigFromEnv()
	if err != nil {
		return err
	}
	if analysisRuntime != nil && sandboxConfig.URL == "" {
		slog.Warn("Analysis and Improvement require the OpenSandbox runner; historical results remain available")
		analysisRuntime = nil
	}
	handler, err := control.NewHTTPHandler(store, control.HTTPConfig{Sandbox: sandboxConfig, Auth: control.AuthConfig{
		GitHubClientID:        githubClientID,
		GitHubClientSecret:    githubClientSecret,
		RedirectURL:           redirectURL,
		SecureCookies:         strings.HasPrefix(redirectURL, "https://"),
		GatewaySecret:         gatewaySecret,
		APITokenEncryptionKey: apiTokenEncryptionKey,
	}, Engine: analysisRuntime, Traces: traceStore, Ingress: traceIngress, Workers: workerConfig, Ingestion: ingestConfig})
	if err != nil {
		return err
	}
	defer handler.Close()
	if sandboxConfig.URL != "" {
		gatewayAddr := env("OPENFLYWHEEL_SANDBOX_GATEWAY_ADDR", "0.0.0.0:18788")
		listener, listenErr := net.Listen("tcp", gatewayAddr)
		if listenErr != nil {
			return fmt.Errorf("sandbox gateway: %w", listenErr)
		}
		gateway := &http.Server{Handler: handler.ModelGateway(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
		defer gateway.Close()
		go func() {
			if e := gateway.Serve(listener); e != nil && !errors.Is(e, http.ErrServerClosed) {
				slog.Error("sandbox gateway stopped", "error", e)
				stop()
			}
		}()
	}

	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("openflywheel-server listening", "address", address)
	err = server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			result = append(result, part)
		}
	}
	return result
}

func validateBinding(
	ip net.IP,
	allowRemote bool,
	internalMode bool,
	gatewaySecret string,
	githubClientID string,
	githubClientSecret string,
	redirectURL string,
) error {
	if ip.IsLoopback() {
		return nil
	}
	if !allowRemote {
		return errors.New("remote binding requires OPENFLYWHEEL_ALLOW_REMOTE=1")
	}
	if internalMode {
		if len(gatewaySecret) < 32 {
			return errors.New("internal remote binding requires a 32+ character OPENFLYWHEEL_GATEWAY_SECRET")
		}
		return nil
	}
	if githubClientID == "" || githubClientSecret == "" ||
		!strings.HasPrefix(redirectURL, "https://") {
		return errors.New(
			"remote binding requires GitHub OAuth and an HTTPS redirect URL",
		)
	}
	return nil
}
