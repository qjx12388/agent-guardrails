package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/store"
)

func cmdDB(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aguard db <status|verify|backup> [flags]")
		return 2
	}
	switch args[0] {
	case "status":
		return cmdDBStatus(args[1:])
	case "verify":
		return cmdDBVerify(args[1:])
	case "backup":
		return cmdDBBackup(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "aguard db: unknown subcommand %q (expected status|verify|backup)\n", args[0])
		return 2
	}
}

func openStoreForDB() (*store.Store, int) {
	home, err := config.Home()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard db: %v\n", err)
		return nil, 1
	}
	cfg := config.Defaults(home)
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard db: %v\n", err)
		return nil, 1
	}
	return st, 0
}

func cmdDBStatus(args []string) int {
	fs := flag.NewFlagSet("db status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st, code := openStoreForDB()
	if code != 0 {
		return code
	}
	defer st.Close()

	rep, err := st.MigrationStatus()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard db status: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("SQLite DB Status: %s\n", rep.DBPath)
	fmt.Printf("  schema_version : v%d (user_version=%d, max=v%d)\n", rep.CurrentVersion, rep.UserVersion, rep.MaxVersion)
	fmt.Printf("  journal_mode   : %s\n", rep.JournalMode)
	fmt.Printf("  pending        : %v\n", rep.PendingVersions)
	fmt.Printf("  applied        : %d\n", len(rep.AppliedMigrations))
	for _, am := range rep.AppliedMigrations {
		ck := am.Checksum
		if ck == "" {
			ck = "(legacy-pre-v5)"
		} else if len(ck) > 12 {
			ck = ck[:12]
		}
		fmt.Printf("    - v%d applied=%s checksum=%s\n", am.Version, am.AppliedAt, ck)
	}
	fmt.Printf("  backups        : %d\n", len(rep.Backups))
	for _, bk := range rep.Backups {
		fmt.Printf("    - %s (%s)\n", bk.Name, formatBytes(bk.SizeBytes))
	}
	return 0
}

func cmdDBVerify(args []string) int {
	fs := flag.NewFlagSet("db verify", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st, code := openStoreForDB()
	if code != 0 {
		return code
	}
	defer st.Close()

	rep, err := st.Verify()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard db verify: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Printf("SQLite DB Verify: ok=%v (schema=v%d user_version=%d integrity=%s fk_errors=%d checksum_issues=%d)\n",
			rep.OK, rep.CurrentVersion, rep.UserVersion, rep.IntegrityCheck, len(rep.ForeignKeyErrors), len(rep.ChecksumIssues))
		for _, fe := range rep.ForeignKeyErrors {
			fmt.Printf("  fk_error: %s\n", fe)
		}
		for _, ci := range rep.ChecksumIssues {
			fmt.Printf("  checksum_issue v%d: %s\n", ci.Version, ci.Message)
		}
	}
	if !rep.OK {
		return 1
	}
	return 0
}

func cmdDBBackup(args []string) int {
	fs := flag.NewFlagSet("db backup", flag.ContinueOnError)
	outPath := fs.String("out", "", "destination backup path (default <state.db>.bak-v<ver>-<ts>)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st, code := openStoreForDB()
	if code != 0 {
		return code
	}
	defer st.Close()

	path, size, err := st.Backup(*outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard db backup: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"schema_version": "1",
			"path":           path,
			"size_bytes":     size,
			"mode":           "0600",
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("Created SQLite backup: %s (%s, mode=0600)\n", path, formatBytes(size))
	return 0
}
