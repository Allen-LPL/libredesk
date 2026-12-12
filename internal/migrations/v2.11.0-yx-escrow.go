package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_11_0_YX_ESCROWSQL holds the idempotent DDL statements for the YX multi-party
// escrow and official CS staff verification extensions.
const V2_11_0_YX_ESCROWSQL = `
ALTER TABLE conversation_participants
	ADD COLUMN IF NOT EXISTS role VARCHAR(24) NOT NULL DEFAULT 'agent',
	ADD COLUMN IF NOT EXISTS is_muted BOOLEAN NOT NULL DEFAULT FALSE,
	ADD COLUMN IF NOT EXISTS joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	ADD COLUMN IF NOT EXISTS left_at TIMESTAMPTZ NULL;

CREATE INDEX IF NOT EXISTS idx_conv_participants_user
	ON conversation_participants(user_id, left_at);

CREATE TABLE IF NOT EXISTS escrow_rooms (
	conversation_id BIGINT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
	order_no VARCHAR(64) NOT NULL UNIQUE,
	game_alias VARCHAR(32) NOT NULL,
	product_id BIGINT NOT NULL,
	product_code VARCHAR(32) NOT NULL,
	price_cents BIGINT NOT NULL,
	escrow_stage SMALLINT NOT NULL DEFAULT 1,
	contract_no VARCHAR(64) NULL,
	ai_handoff_summary TEXT NULL,
	snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_escrow_rooms_stage_updated
	ON escrow_rooms(escrow_stage, updated_at);

CREATE TABLE IF NOT EXISTS cs_staff_identities (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	staff_code VARCHAR(32) NOT NULL UNIQUE,
	qq_number VARCHAR(32) NULL,
	wx_id VARCHAR(64) NULL,
	display_name VARCHAR(64) NOT NULL,
	is_active BOOLEAN NOT NULL DEFAULT TRUE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_cs_staff_identities_qq
	ON cs_staff_identities(qq_number) WHERE qq_number IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_cs_staff_identities_wx
	ON cs_staff_identities(wx_id) WHERE wx_id IS NOT NULL;
`

func V2_11_0_YX_ESCROW(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(V2_11_0_YX_ESCROWSQL)
	return err
}
