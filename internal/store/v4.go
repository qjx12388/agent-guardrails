package store

import (
	"time"
)

// PolicyBundleRecord records provenance for an applied policy bundle (schema v4).
type PolicyBundleRecord struct {
	BundleID    string `json:"bundle_id"`
	Version     string `json:"version"`
	SourcePath  string `json:"source_path"`
	SHA256      string `json:"sha256"`
	SigVerified bool   `json:"sig_verified"`
	KeyID       string `json:"key_id,omitempty"`
	AppliedAt   string `json:"applied_at"`
}

// RecordPolicyBundle upserts provenance metadata for an applied policy bundle.
func (s *Store) RecordPolicyBundle(rec PolicyBundleRecord) error {
	if rec.AppliedAt == "" {
		rec.AppliedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	verifiedInt := 0
	if rec.SigVerified {
		verifiedInt = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO policy_bundles(bundle_id, version, source_path, sha256, sig_verified, key_id, applied_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(bundle_id) DO UPDATE SET
		   version=excluded.version,
		   source_path=excluded.source_path,
		   sha256=excluded.sha256,
		   sig_verified=excluded.sig_verified,
		   key_id=excluded.key_id,
		   applied_at=excluded.applied_at`,
		rec.BundleID, rec.Version, rec.SourcePath, rec.SHA256, verifiedInt, rec.KeyID, rec.AppliedAt,
	)
	return err
}

// ListPolicyBundles returns recorded policy bundles ordered newest first.
func (s *Store) ListPolicyBundles() ([]PolicyBundleRecord, error) {
	rows, err := s.db.Query(
		`SELECT bundle_id, version, source_path, sha256, sig_verified, key_id, applied_at
		 FROM policy_bundles ORDER BY applied_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PolicyBundleRecord
	for rows.Next() {
		var rec PolicyBundleRecord
		var verifiedInt int
		if err := rows.Scan(&rec.BundleID, &rec.Version, &rec.SourcePath, &rec.SHA256, &verifiedInt, &rec.KeyID, &rec.AppliedAt); err != nil {
			return nil, err
		}
		rec.SigVerified = verifiedInt == 1
		out = append(out, rec)
	}
	return out, rows.Err()
}
