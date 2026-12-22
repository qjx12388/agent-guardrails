package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/sync"
)

func cmdSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "print exact outbound JSON payload with zero network egress")
	endpoint := fs.String("endpoint", "", "Team Governance API URL (https://... or loopback http:// for testing)")
	orgID := fs.String("org", "", "organization ID")
	memberID := fs.String("member", "", "pseudonymous or team member ID")
	since := fs.String("since", "", "filter calls/canary runs by duration (e.g. 24h, 7d)")
	tokenEnv := fs.String("token-env", "", "env var containing bearer token (default AGUARD_SYNC_TOKEN)")
	includeRepoHash := fs.Bool("include-repo-hash", false, "opt-in: include SHA-256 repo_hash (never repo_path)")
	pullBundle := fs.String("pull-bundle", "", "pull and verify signed org policy bundle URL")
	sigURL := fs.String("sig-url", "", "detached Ed25519 signature URL for --pull-bundle")
	pubKey := fs.String("pubkey", "", "public key override (<key_id>:<base64>) for --pull-bundle")
	repoFlag := fs.String("repo", "", "repository root path for --pull-bundle")
	canaryWebhook := fs.String("canary-webhook", "", "post metadata-only canary summary webhook URL")
	canaryFormat := fs.String("canary-webhook-format", "slack", "canary webhook format: slack|github")
	asJSON := fs.Bool("json", false, "output JSON result")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoRoot := ""
	if strings.TrimSpace(*pullBundle) != "" {
		var err error
		repoRoot, err = snapshot.DetectRepoRoot(*repoFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
			return 1
		}
	}

	// Load global config first so repo .aguard.yaml can never widen sync settings.
	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	effEndpoint := strings.TrimSpace(*endpoint)
	if effEndpoint == "" {
		effEndpoint = strings.TrimSpace(env.cfg.Sync.Endpoint)
	}
	effOrg := strings.TrimSpace(*orgID)
	if effOrg == "" {
		effOrg = strings.TrimSpace(env.cfg.Sync.OrgID)
	}
	effMember := strings.TrimSpace(*memberID)
	if effMember == "" {
		effMember = strings.TrimSpace(env.cfg.Sync.MemberID)
	}
	effTokenEnv := strings.TrimSpace(*tokenEnv)
	if effTokenEnv == "" {
		effTokenEnv = strings.TrimSpace(env.cfg.Sync.TokenEnv)
	}
	if effTokenEnv == "" {
		effTokenEnv = config.DefaultSyncTokenEnv
	}
	effToken := os.Getenv(effTokenEnv)
	effIncludeRepoHash := *includeRepoHash || config.BoolOr(env.cfg.Sync.IncludeRepoHash, false)

	sinceTS := ""
	if *since != "" {
		var err error
		sinceTS, err = parseSinceDuration(*since)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
			return 2
		}
	}

	// 1. Handle --pull-bundle (pull-only signed policy bundle with non-widening clamp).
	if strings.TrimSpace(*pullBundle) != "" {
		if *dryRun {
			out, _ := json.MarshalIndent(map[string]any{
				"schema_version": "1",
				"dry_run":        true,
				"pull_bundle":    *pullBundle,
				"repo_root":      repoRoot,
			}, "", "  ")
			fmt.Println(string(out))
			return 0
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := syncclient.PullBundle(ctx, nil, *pullBundle, *sigURL, *pubKey, effToken, env.cfg, env.pricing, repoRoot, env.store)
		if err != nil {
			var ve *syncclient.ValidationError
			if errors.As(err, &ve) {
				fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
				return 2
			}
			fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
			return 1
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
		}
		if *asJSON {
			out, _ := json.MarshalIndent(map[string]any{
				"schema_version": "1",
				"action":         "pull_bundle",
				"bundle":         res,
			}, "", "  ")
			fmt.Println(string(out))
			return 0
		}
		fmt.Printf("Pulled and verified policy bundle %s (v%s, key_id=%s) -> %s\n",
			res.BundleID, res.Version, res.KeyID, res.DestPath)
		return 0
	}

	payload, wire, err := syncclient.BuildPayload(env.store, syncclient.BuildOptions{
		OrgID:           effOrg,
		MemberID:        effMember,
		SinceTS:         sinceTS,
		IncludeRepoHash: effIncludeRepoHash,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
		return 1
	}

	// 2. Handle --canary-webhook (metadata-only summary, zero prompt fixtures).
	if strings.TrimSpace(*canaryWebhook) != "" {
		if len(payload.CanarySummaries) == 0 {
			fmt.Fprintln(os.Stderr, "aguard sync: no canary runs recorded to post")
			return 1
		}
		latest := payload.CanarySummaries[0]
		if *dryRun {
			wb, err := syncclient.BuildCanaryWebhookPayload(*canaryFormat, latest)
			if err != nil {
				fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
				return 2
			}
			fmt.Print(string(wb))
			return 0
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, status, err := syncclient.PostCanaryWebhook(ctx, nil, *canaryWebhook, *canaryFormat, latest, effToken)
		if err != nil {
			var ve *syncclient.ValidationError
			if errors.As(err, &ve) {
				fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
				return 2
			}
			fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
			return 1
		}
		if *asJSON {
			out, _ := json.MarshalIndent(map[string]any{
				"schema_version": "1",
				"action":         "canary_webhook",
				"http_status":    status,
				"run_id":         latest.RunID,
				"format":         *canaryFormat,
			}, "", "  ")
			fmt.Println(string(out))
			return 0
		}
		fmt.Printf("Posted metadata-only canary summary (%s, format=%s, HTTP %d)\n", latest.RunID, *canaryFormat, status)
		return 0
	}

	// 3. --dry-run prints exact wire bytes with zero network egress.
	if *dryRun {
		fmt.Print(string(wire))
		return 0
	}

	// 4. Push requires explicit opt-in via sync.enabled=true OR explicit --endpoint.
	if effEndpoint == "" {
		if !config.BoolOr(env.cfg.Sync.Enabled, false) {
			fmt.Fprintln(os.Stderr, "aguard sync: sync is opt-in and disabled by default (pass --dry-run to inspect payload, or set sync.enabled: true / --endpoint <url>)")
			return 2
		}
		fmt.Fprintln(os.Stderr, "aguard sync: missing --endpoint (or sync.endpoint in config.yaml)")
		return 2
	}
	if !config.BoolOr(env.cfg.Sync.Enabled, false) && strings.TrimSpace(*endpoint) == "" {
		fmt.Fprintln(os.Stderr, "aguard sync: sync.enabled is false; refusing network egress")
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	status, err := syncclient.PushPayload(ctx, nil, effEndpoint, effToken, wire)
	if err != nil {
		var ve *syncclient.ValidationError
		if errors.As(err, &ve) {
			fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "aguard sync: %v\n", err)
		return 1
	}

	if *asJSON {
		out, _ := json.MarshalIndent(map[string]any{
			"schema_version":   "1",
			"action":           "push",
			"http_status":      status,
			"calls":            len(payload.Calls),
			"canary_summaries": len(payload.CanarySummaries),
			"policy_bundles":   len(payload.PolicyBundles),
			"bytes_sent":       len(wire),
		}, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	fmt.Printf("Synced metadata-only payload (HTTP %d, calls=%d, canaries=%d, bundles=%d, bytes=%d)\n",
		status, len(payload.Calls), len(payload.CanarySummaries), len(payload.PolicyBundles), len(wire))
	return 0
}
