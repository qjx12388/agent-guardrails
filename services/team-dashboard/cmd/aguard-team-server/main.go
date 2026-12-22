package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	teamdashboard "github.com/agent-guardrails/aguard/services/team-dashboard"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18400", "listen address (host:port)")
	orgID := flag.String("org", "default-org", "initial organization ID")
	tokenEnv := flag.String("token-env", "AGUARD_TEAM_TOKEN", "environment variable containing admin bearer token")
	bundleFile := flag.String("bundle", "", "optional path to signed policy bundle YAML")
	bundleSigFile := flag.String("bundle-sig", "", "optional path to detached Ed25519 signature file")
	flag.Parse()

	srv, err := teamdashboard.New()
	if err != nil {
		log.Fatalf("init team dashboard: %v", err)
	}
	tok := os.Getenv(*tokenEnv)
	if tok == "" {
		log.Fatalf("missing bearer token in env var %s", *tokenEnv)
	}
	srv.RegisterToken(tok, *orgID, teamdashboard.RoleAdmin, "bootstrap-admin")

	if *bundleFile != "" && *bundleSigFile != "" {
		by, err := os.ReadFile(*bundleFile)
		if err != nil {
			log.Fatalf("read bundle: %v", err)
		}
		sb, err := os.ReadFile(*bundleSigFile)
		if err != nil {
			log.Fatalf("read bundle sig: %v", err)
		}
		srv.SetOrgBundle(*orgID, by, sb)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}
	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("aguard-team-server listening on http://%s (org=%s, billing=%s, token_markup_pct=%d)\n",
		ln.Addr().String(), *orgID, teamdashboard.BillingModel, teamdashboard.TokenMarkupPct)
	log.Fatal(httpSrv.Serve(ln))
}
