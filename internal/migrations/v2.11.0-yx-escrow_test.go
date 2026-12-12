package migrations

import (
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"golang.org/x/mod/semver"
)

func TestYXEscrowMigrationDDLAndSemver(t *testing.T) {
	if !semver.IsValid("v2.11.0-yx-escrow") {
		t.Fatal("v2.11.0-yx-escrow must be a valid semver string")
	}
	if semver.Compare("v2.11.0-yx-escrow", "v2.10.0-rc.4") <= 0 {
		t.Fatal("v2.11.0-yx-escrow must sort after v2.10.0-rc.4")
	}
	for _, token := range []string{
		"ALTER TABLE conversation_participants",
		"ADD COLUMN IF NOT EXISTS role VARCHAR(24)",
		"ADD COLUMN IF NOT EXISTS is_muted BOOLEAN",
		"ADD COLUMN IF NOT EXISTS joined_at TIMESTAMPTZ",
		"ADD COLUMN IF NOT EXISTS left_at TIMESTAMPTZ",
		"idx_conv_participants_user",
		"CREATE TABLE IF NOT EXISTS escrow_rooms",
		"escrow_stage SMALLINT NOT NULL DEFAULT 1",
		"ai_handoff_summary TEXT NULL",
		"CREATE TABLE IF NOT EXISTS cs_staff_identities",
		"staff_code VARCHAR(32) NOT NULL UNIQUE",
	} {
		if !strings.Contains(V2_11_0_YX_ESCROWSQL, token) {
			t.Fatalf("migration SQL missing expected token %q", token)
		}
	}
}

func TestYXEscrowMigrationIdempotent(t *testing.T) {
	db := testutil.NewDB(t, "yx_escrow_migration")

	// Drop and re-apply twice to verify upgrade path + idempotency.
	db.MustExec(`
		DROP TABLE IF EXISTS cs_staff_identities;
		DROP TABLE IF EXISTS escrow_rooms;
		ALTER TABLE conversation_participants
			DROP COLUMN IF EXISTS role,
			DROP COLUMN IF EXISTS is_muted,
			DROP COLUMN IF EXISTS joined_at,
			DROP COLUMN IF EXISTS left_at;
	`)

	for i := range 2 {
		if err := V2_11_0_YX_ESCROW(db, nil, nil); err != nil {
			t.Fatalf("run %d: V2_11_0_YX_ESCROW failed: %v", i+1, err)
		}
	}

	var colCount int
	if err := db.Get(&colCount, `
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = 'conversation_participants'
		  AND column_name IN ('role', 'is_muted', 'joined_at', 'left_at')
	`); err != nil || colCount != 4 {
		t.Fatalf("expected 4 new columns on conversation_participants, got %d (err=%v)", colCount, err)
	}

	var tableCount int
	if err := db.Get(&tableCount, `
		SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = 'public'
		  AND table_name IN ('escrow_rooms', 'cs_staff_identities')
	`); err != nil || tableCount != 2 {
		t.Fatalf("expected escrow_rooms and cs_staff_identities tables, got %d (err=%v)", tableCount, err)
	}
}
