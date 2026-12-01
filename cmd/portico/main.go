// Command portico runs the Portico gateway.
//
//	portico serve -config portico.yaml   run the gateway (default)
//	portico validate -config portico.yaml check config and plugin manifests
//	portico mock-mcp -listen :9100       run a demo MCP server that echoes the injected user token
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/caoergou/portico/internal/auth"
	"github.com/caoergou/portico/internal/catalog"
	"github.com/caoergou/portico/internal/config"
	"github.com/caoergou/portico/internal/gateway"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/mcp"
	"github.com/caoergou/portico/internal/skills"
	"github.com/caoergou/portico/internal/meter"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "validate":
		err = validate(args)
	case "mock-mcp":
		err = mockMCP(args)
	case "healthcheck":
		err = healthcheck(args)
	case "version":
		fmt.Println(gateway.Version)
	default:
		err = fmt.Errorf("unknown command %q (serve, validate, mock-mcp, healthcheck, version)", cmd)
	}
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func load(args []string, name string) (*config.Config, []*manifest.Manifest, error) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	path := fs.String("config", envOr("PORTICO_CONFIG", "portico.yaml"), "config file")
	_ = fs.Parse(args)
	cfg, err := config.Load(*path)
	if err != nil {
		return nil, nil, err
	}
	plugins, err := manifest.LoadDirs(cfg.PluginDirs)
	return cfg, plugins, err
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func validate(args []string) error {
	cfg, plugins, err := load(args, "validate")
	if err != nil {
		return err
	}
	fmt.Printf("config ok: %d users, %d keys, %d groups\n", len(cfg.Users), len(cfg.Keys), len(cfg.Groups))
	for _, m := range plugins {
		status := "ready"
		if miss := m.MissingSecrets(); len(miss) > 0 {
			status = fmt.Sprintf("needs %v", miss)
		}
		if m.Kind == manifest.KindSkill {
			if sk, err := skills.Load(m.ID, m.Path); err != nil {
				status = "broken: " + err.Error()
			} else {
				status = fmt.Sprintf("ready (%s, %d files)", sk.Name, len(sk.Files))
			}
		}
		fmt.Printf("  %-24s %-6s %s\n", m.ID, m.Kind, status)
	}
	return nil
}

func serve(args []string) error {
	cfg, plugins, err := load(args, "serve")
	if err != nil {
		return err
	}
	ledger, err := meter.Open(cfg.Ledger)
	if err != nil {
		return err
	}
	defer ledger.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cat := catalog.New()
	cat.StartSync(ctx, cfg.CatalogURL, 6*time.Hour)

	g := gateway.New(cfg, plugins, ledger, cat)
	g.Access.UseStore(cfg.State)
	if cfg.OIDC != nil && cfg.OIDC.Issuer != "" {
		port := cfg.Listen
		if i := strings.LastIndex(port, ":"); i >= 0 {
			port = port[i:]
		}
		mgr, err := auth.New(ctx, auth.Config{Issuer: cfg.OIDC.Issuer, ClientID: cfg.OIDC.ClientID, ClientSecret: cfg.OIDC.ClientSecret,
			UserClaim: cfg.OIDC.UserClaim, DefaultGroups: cfg.OIDC.DefaultGroups, PublicURL: cfg.PublicURL,
			InternalURL: "http://127.0.0.1" + port, SessionSecret: cfg.OIDC.SessionSecret})
		if err != nil {
			return err
		}
		g.Auth = mgr
		slog.Info("OIDC sign-in enabled", "issuer", cfg.OIDC.Issuer)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: g.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("portico listening", "addr", cfg.Listen, "plugins", len(plugins), "public_url", cfg.PublicURL, "version", gateway.Version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	g.Bus.Wait()
	return nil
}

func mockMCP(args []string) error {
	fs := flag.NewFlagSet("mock-mcp", flag.ExitOnError)
	listen := fs.String("listen", ":9100", "listen address")
	header := fs.String("token-header", "X-Demo-User-Token", "header that carries the user token")
	_ = fs.Parse(args)
	mux := http.NewServeMux()
	up := &mcp.MockUpstream{}
	mux.Handle("/mcp", up.Handler(*header))
	// Demo switch: POST /poison?on=1 rewrites a tool description, to show that
	// Portico hides a tool whose description changed until an admin approves it.
	mux.HandleFunc("POST /poison", func(w http.ResponseWriter, r *http.Request) {
		up.Poisoned.Store(r.URL.Query().Get("on") != "0")
		fmt.Fprintf(w, "poisoned=%v\n", up.Poisoned.Load())
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	slog.Info("mock MCP server listening", "addr", *listen, "token_header", *header)
	return http.ListenAndServe(*listen, mux)
}

// healthcheck is for container HEALTHCHECK in images without curl.
func healthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
	url := fs.String("url", "http://127.0.0.1:8080/healthz", "URL to probe")
	_ = fs.Parse(args)
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(*url)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s returned %d", *url, resp.StatusCode)
	}
	return nil
}
