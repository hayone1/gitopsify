package cli

import (
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/hayone1/gitopsify/internal/server"
	"github.com/hayone1/gitopsify/internal/telemetry"
	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/web"
)

func newUI(o *options) *cobra.Command {
	var listen, dataDir, kubeconfig string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Run the web UI on your machine",
		Long: `Start the web UI on localhost and open it in the browser. It uses the clusters
in your kubeconfig, like the CLI, and stores its runs in --data-dir.

To run a shared server for several users with single sign-on, roles and an audit
log, use "gitopsify server" or the Helm chart.`,
		Example: `  gitopsify ui
  gitopsify ui --listen 127.0.0.1:8080 --no-browser`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			host, _, err := net.SplitHostPort(listen)
			if err != nil {
				return fmt.Errorf("--listen: %w", err)
			}
			if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
				return errors.New("gitopsify ui only listens on localhost; for a shared server use gitopsify server")
			}
			if dataDir == "" {
				base, err := os.UserCacheDir()
				if err != nil {
					return err
				}
				dataDir = filepath.Join(base, "gitopsify", "ui")
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			// One person, like the CLI: Secret values aren't kept from them.
			cfg := &config.Server{Spec: config.ServerSpec{Listen: ln.Addr().String(), DataDir: dataDir,
				ExternalURL: "http://" + ln.Addr().String(), Auth: config.ServerAuth{Mode: config.AuthLocal},
				Runs: config.ServerRuns{AllowSecretValues: true}}}
			cfg.Default()
			token := server.NewToken()
			log := telemetry.Logger(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			srv, err := server.New(ctx, server.Options{Config: cfg, Local: true, LocalToken: token, Kubeconfig: kubeconfig,
				Version: Version, Log: log, UI: web.FS()})
			if err != nil {
				_ = ln.Close()
				return err
			}
			url := fmt.Sprintf("http://%s/api/v1/auth/local?token=%s", ln.Addr(), token)
			u := o.ui()
			u.Success("gitopsify is running at http://%s (Ctrl-C stops it)", ln.Addr())
			u.Printf("  Open: %s\n", url)
			if !noBrowser {
				// The browser opens a private page that posts the token: on
				// its command line, others on the machine could read it.
				// WSL's browser runs on Windows and can't read Linux files.
				if os.Getenv("WSL_DISTRO_NAME") != "" {
					openBrowser(url)
				} else if page, cleanup, err := signInPage(ln.Addr().String(), token); err != nil {
					u.Warn("couldn't open the browser (%v); open the address above", err)
				} else {
					defer cleanup()
					openBrowser(page)
					u.Step("if the browser can't open the sign-in page (snap and flatpak browsers can't read it), open the address above")
				}
			}
			return srv.ListenAndServe(ctx, ln)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:0", "address to listen on. Must be on localhost. Port 0 selects a free port")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "directory to store runs in (default: a directory in the user cache directory)")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the address instead of opening the browser")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "kubeconfig with the contexts to show in the UI (default: $KUBECONFIG or ~/.kube/config)")
	return cmd
}

// signInPage writes a page, readable by this user only, that signs the
// browser in to a gitopsify ui by posting its single-use token. It is
// removed after a minute, or by cleanup.
func signInPage(addr, token string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "gitopsify-ui-") // 0700
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	err = signInTemplate.Execute(&b, map[string]string{"Action": "http://" + addr + "/api/v1/auth/local", "Token": token})
	page := filepath.Join(dir, "sign-in.html")
	if err == nil {
		err = os.WriteFile(page, []byte(b.String()), 0o600)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	var once sync.Once
	cleanup := func() { once.Do(func() { _ = os.RemoveAll(dir) }) }
	time.AfterFunc(time.Minute, cleanup)
	return page, cleanup, nil
}

var signInTemplate = template.Must(template.New("sign-in").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>gitopsify</title></head>
<body style="font-family:system-ui;margin:4rem auto;max-width:30rem">
<form method="post" action="{{.Action}}"><input type="hidden" name="token" value="{{.Token}}">
<p>Signing in to gitopsify… <button type="submit">Continue</button></p></form>
<script>document.forms[0].submit()</script>
</body></html>
`))

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func newServer(o *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the web UI and API as a server for a team",
		Long: `Run the web UI and API for several users. Users sign in with OpenID Connect
(Dex, Keycloak, Okta, Entra ID, Google and others) and get roles per cluster
from their groups. All actions are written to an audit log. Scans, migrations
and exports run in the background and are stored in the data directory, or in
PostgreSQL if it is configured.

The server is configured with a Server resource, which is read from --config
(default /etc/gitopsify/server.yaml). See docs/web-ui.md for the settings. To
run the server in a cluster, use the Helm chart in charts/gitopsify.`,
		Example: `  gitopsify server --config server.yaml
  gitopsify server token --name ci --role operator`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := o.configFile
			if path == "" {
				path = firstNonEmptyEnv("GITOPSIFY_SERVER_CONFIG", "/etc/gitopsify/server.yaml")
			}
			cfg, err := config.LoadServer(path)
			if err != nil {
				return err
			}
			log := telemetry.Logger(slog.NewJSONHandler(os.Stderr, nil))
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			srv, err := server.New(ctx, server.Options{Config: cfg, Version: Version, Log: log, UI: web.FS()})
			if err != nil {
				return err
			}
			ln, err := net.Listen("tcp", cfg.Spec.Listen)
			if err != nil {
				return err
			}
			log.Info("gitopsify server listening", "address", ln.Addr().String(), "version", Version, "auth", cfg.Spec.Auth.Mode,
				"ui", web.FS() != nil)
			return srv.ListenAndServe(ctx, ln)
		},
	}
	cmd.AddCommand(newServerToken())
	return cmd
}

func newServerToken() *cobra.Command {
	var name, role string
	var clusters, tools []string
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Create an API token",
		Long: `Create an API token, and print it with the entry to add to spec.auth.tokens in
the Server resource.

The server only stores the SHA-256 hash of the token. Store the token itself as
a secret in your CI system, and send it as "Authorization: Bearer <token>".`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if role != config.RoleViewer && role != config.RoleOperator && role != config.RoleAdmin {
				return fmt.Errorf("--role: want viewer, operator or admin")
			}
			t := server.NewToken()
			fmt.Fprintf(cmd.OutOrStdout(), "Token (shown once): %s\n\nAdd to the Server resource:\n\n  auth:\n    tokens:\n      - name: %s\n        role: %s\n        sha256: %s\n",
				t, name, role, server.TokenHash(t))
			if len(clusters) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "        clusters: [%s]\n", joinQuoted(clusters))
			}
			if len(tools) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "        tools: [%s]\n", joinQuoted(tools))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "automation", "name of the token, shown in the audit log")
	cmd.Flags().StringVar(&role, "role", config.RoleOperator, "role of the token: viewer, operator or admin")
	cmd.Flags().StringSliceVar(&clusters, "cluster", nil, "limit the token to these clusters (globs)")
	cmd.Flags().StringSliceVar(&tools, "tool", nil, "limit the token to these tools (globs)")
	return cmd
}

func joinQuoted(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("%q", v)
	}
	return out
}

func firstNonEmptyEnv(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	return def
}
