package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/policy"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/signing"
	"github.com/agent-guardrails/aguard/internal/snapshot"
)

func cmdPolicy(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard policy <export|verify|apply|show> [flags]")
		return 2
	}
	switch args[0] {
	case "export":
		return cmdPolicyExport(args[1:])
	case "verify":
		return cmdPolicyVerify(args[1:])
	case "apply":
		return cmdPolicyApply(args[1:])
	case "show":
		return cmdPolicyShow(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "aguard policy: unknown subcommand %q (expected export|verify|apply|show)\n", args[0])
		return 2
	}
}

func cmdPolicyExport(args []string) int {
	fs := flag.NewFlagSet("policy export", flag.ContinueOnError)
	outPath := fs.String("o", ".aguard-bundle.yaml", "output bundle YAML path")
	includeRouting := fs.Bool("include-routing", false, "include routing rules in exported bundle")
	repoFlag := fs.String("repo", "", "repository root path")
	bundleID := fs.String("bundle-id", "", "bundle_id value")
	bundleVersion := fs.String("version", "1.0.0", "bundle version")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoRoot, _ := snapshot.DetectRepoRoot(*repoFlag)
	cfg, warnings, err := config.Load(repoRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy export: %v\n", err)
		return 2
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
	}
	b, raw, err := policy.Export(cfg, *includeRouting, repoRoot, *bundleID, *bundleVersion)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy export: %v\n", err)
		return 2
	}
	if err := config.WriteAtomic(*outPath, raw, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy export: write %s: %v\n", *outPath, err)
		return 1
	}
	fmt.Printf("Exported policy bundle %s (v%s, sha256=%s) -> %s\n", b.BundleID, b.Version, signing.SHA256Hex(raw), *outPath)
	return 0
}

func cmdPolicyVerify(args []string) int {
	fs := flag.NewFlagSet("policy verify", flag.ContinueOnError)
	filePath := fs.String("f", ".aguard-bundle.yaml", "policy bundle YAML file path")
	sigFile := fs.String("sig-file", "", "detached Ed25519 signature file (<bundle>.sig default)")
	pubKey := fs.String("pubkey", "", "public key override (<key_id>:<base64>)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	raw, err := os.ReadFile(*filePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy verify: %v\n", err)
		return 1
	}
	tbl, _ := pricing.LoadEmbedded()
	if home, herr := config.Home(); herr == nil {
		if loaded, lerr := pricing.LoadFile(config.Defaults(home).PricingPath()); lerr == nil {
			tbl = loaded
		}
	}
	b, err := policy.ParseAndValidate(raw, tbl)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy verify: %v\n", err)
		return 2
	}

	sigVerified := false
	keyID := ""
	shaHex := signing.SHA256Hex(raw)
	sigPath := strings.TrimSpace(*sigFile)
	if sigPath == "" {
		if _, serr := os.Stat(*filePath + ".sig"); serr == nil {
			sigPath = *filePath + ".sig"
		}
	}
	if sigPath != "" || strings.TrimSpace(*pubKey) != "" {
		_, keyID, shaHex, err = policy.VerifyBundleFile(*filePath, *sigFile, *pubKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard policy verify: %v\n", err)
			return 1
		}
		sigVerified = true
	}

	if *asJSON {
		out, _ := json.MarshalIndent(map[string]any{
			"schema_version": "1",
			"ok":             true,
			"bundle_id":      b.BundleID,
			"version":        b.Version,
			"sha256":         shaHex,
			"sig_verified":   sigVerified,
			"key_id":         keyID,
		}, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	fmt.Printf("OK policy bundle %s (v%s, sha256=%s, sig_verified=%v, key_id=%s)\n", b.BundleID, b.Version, shaHex, sigVerified, keyID)
	return 0
}

func cmdPolicyApply(args []string) int {
	fs := flag.NewFlagSet("policy apply", flag.ContinueOnError)
	filePath := fs.String("f", "", "policy bundle YAML file path")
	scope := fs.String("scope", "repo", "target scope: repo|global")
	repoFlag := fs.String("repo", "", "repository root path (for --scope repo)")
	verifySig := fs.Bool("verify-sig", false, "require valid detached Ed25519 signature")
	sigFile := fs.String("sig-file", "", "detached Ed25519 signature file override")
	pubKey := fs.String("pubkey", "", "public key override (<key_id>:<base64>)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*filePath) == "" {
		fmt.Fprintln(os.Stderr, "usage: aguard policy apply -f <bundle.yaml> [--scope repo|global] [--verify-sig]")
		return 2
	}

	targetScope := strings.ToLower(strings.TrimSpace(*scope))
	if targetScope != "repo" && targetScope != "global" {
		fmt.Fprintf(os.Stderr, "aguard policy apply: invalid --scope %q (expected repo or global)\n", *scope)
		return 2
	}

	repoRoot := ""
	if targetScope == "repo" {
		var err error
		repoRoot, err = snapshot.DetectRepoRoot(*repoFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
			return 1
		}
	}

	// Read and verify signature BEFORE touching target config or opening global mutating paths.
	raw, err := os.ReadFile(*filePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
		return 1
	}

	sigVerified := false
	keyID := ""
	if *verifySig || strings.TrimSpace(*sigFile) != "" {
		_, keyID, _, err = policy.VerifyBundleFile(*filePath, *sigFile, *pubKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
			return 1
		}
		sigVerified = true
	}

	// Open global ceiling (without repo overrides!) for non-widening enforcement.
	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	b, err := policy.ParseAndValidate(raw, env.pricing)
	if err != nil {
		var ve *policy.ValidationError
		if errors.As(err, &ve) {
			fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
		return 1
	}

	var warns []string
	destPath := env.cfg.ConfigPath()
	if targetScope == "repo" {
		warns, destPath, err = policy.ApplyToRepo(b, raw, *filePath, sigVerified, keyID, env.cfg, repoRoot, env.store)
	} else {
		warns, err = policy.ApplyToGlobal(b, raw, *filePath, sigVerified, keyID, env.cfg, env.store)
	}
	if err != nil {
		var ve *policy.ValidationError
		if errors.As(err, &ve) {
			fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "aguard policy apply: %v\n", err)
		return 1
	}
	for _, w := range warns {
		fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
	}
	fmt.Printf("Applied policy bundle %s (v%s, scope=%s, sig_verified=%v) -> %s\n", b.BundleID, b.Version, targetScope, sigVerified, destPath)
	return 0
}

func cmdPolicyShow(args []string) int {
	fs := flag.NewFlagSet("policy show", flag.ContinueOnError)
	repoFlag := fs.String("repo", "", "repository root path")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repoRoot, _ := snapshot.DetectRepoRoot(*repoFlag)
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	eff, err := policy.ShowEffective(repoRoot, env.store)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard policy show: %v\n", err)
		return 1
	}
	if *asJSON {
		out, _ := json.MarshalIndent(eff, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	fmt.Printf("%-24s %-20s %s\n", "FIELD", "VALUE", "PROVENANCE")
	for _, f := range eff.Fields {
		fmt.Printf("%-24s %-20v %s\n", f.Key, f.Value, f.Provenance)
	}
	if len(eff.Bundles) > 0 {
		fmt.Printf("\nApplied Bundles (%d):\n", len(eff.Bundles))
		for _, rec := range eff.Bundles {
			fmt.Printf("  %s v%s (sig_verified=%v, key_id=%s, sha256=%.12s)\n", rec.BundleID, rec.Version, rec.SigVerified, rec.KeyID, rec.SHA256)
		}
	}
	return 0
}
