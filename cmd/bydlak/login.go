package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

const loginSyntax = "bydlak login [--endpoint <url>] [--issuer <url>] [--client-id <id>] [--label <name>]"

func runLogin(ctx context.Context, stdout, stderr io.Writer, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	endpoint := gatewayoauth.DefaultEndpoint
	issuer := gatewayoauth.DefaultIssuer
	clientID := gatewayoauth.DefaultClientID
	label := gatewayoauth.DefaultLabel
	noBrowser := false

	fs.StringVar(&endpoint, "endpoint", endpoint, "")
	fs.StringVar(&issuer, "issuer", issuer, "")
	fs.StringVar(&clientID, "client-id", clientID, "")
	fs.StringVar(&label, "label", label, "")
	fs.BoolVar(&noBrowser, "no-browser", false, "")

	if err := fs.Parse(normalizeLongFlags(args)); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if len(fs.Args()) > 0 {
		return fmt.Errorf("login: unexpected argument %q", fs.Args()[0])
	}

	configDir := piwire.AgentConfigDir()
	if configDir == "" {
		return fmt.Errorf("login: cannot determine user config directory")
	}
	st, err := settings.Open(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return fmt.Errorf("login: open settings: %w", err)
	}
	vault, err := secret.Open(filepath.Join(configDir, "secrets"))
	if err != nil {
		return fmt.Errorf("login: open secret vault: %w", err)
	}

	da, err := gatewayoauth.StartDeviceAuth(ctx, issuer, clientID)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}

	openURL := da.VerificationURIComplete
	if openURL == "" {
		openURL = da.VerificationURI
	}
	_, _ = fmt.Fprintf(stdout, "Sign in to %s\n\n", label)
	_, _ = fmt.Fprintf(stdout, "  Code: %s\n", da.UserCode)
	_, _ = fmt.Fprintf(stdout, "  URL:  %s\n\n", openURL)
	if !noBrowser && openURL != "" {
		tryOpenBrowser(openURL)
	}
	_, _ = fmt.Fprintln(stderr, "Waiting for browser authorization… (Ctrl+C to cancel)")

	interval := time.Duration(da.Interval) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	deadline := time.Now().Add(time.Duration(da.ExpiresIn) * time.Second)
	var ts gatewayoauth.TokenSet
	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("login: sign-in code expired — run 'bydlak login' again")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var pending string
		ts, pending, err = gatewayoauth.PollDeviceToken(ctx, da.TokenEndpoint, clientID, da.DeviceCode)
		if err != nil {
			return fmt.Errorf("login: %w", err)
		}
		if pending == "slow_down" {
			interval += 5 * time.Second
			continue
		}
		if pending != "" {
			continue
		}
		break
	}

	encoded, err := gatewayoauth.EncodeTokenSet(ts)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if err := saveOAuthProvider(ctx, st, vault, "", label, endpoint, issuer, clientID, encoded, ts.AccessToken); err != nil {
		return fmt.Errorf("login: save credentials: %w", err)
	}

	_, _ = fmt.Fprintf(stdout, "Signed in to %s (%s).\n", label, strings.TrimSpace(endpoint))
	if origin := gatewayoauth.OriginFromEndpoint(endpoint); origin != "" {
		if snap, err := gatewayoauth.FetchBudget(ctx, origin, func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+ts.AccessToken)
			return nil
		}); err == nil {
			if snap.Email != "" {
				_, _ = fmt.Fprintf(stdout, "  Account: %s\n", snap.Email)
			}
			if snap.PlanName != "" {
				_, _ = fmt.Fprintf(stdout, "  Plan:    %s ($%.2f / month, $%.2f remaining)\n",
					snap.PlanName, snap.TotalCredits, max(0, snap.TotalCredits-snap.TotalUsage))
			} else if snap.TotalCredits > 0 {
				_, _ = fmt.Fprintf(stdout, "  Budget:  $%.2f / month ($%.2f remaining)\n",
					snap.TotalCredits, max(0, snap.TotalCredits-snap.TotalUsage))
			}
		}
	}
	if act, ok := st.Get().Active(); ok && act.DefaultModel != "" {
		_, _ = fmt.Fprintf(stdout, "  Model:   %s\n", act.DefaultModel)
	}
	return nil
}

func tryOpenBrowser(target string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "linux":
		cmd = exec.Command("xdg-open", target)
	default:
		return
	}
	_ = cmd.Start()
}
