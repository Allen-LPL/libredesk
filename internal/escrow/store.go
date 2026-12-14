package escrow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

var (
	ErrNotFound = errors.New("escrow resource not found")
)

// Store abstracts all persistence required by the escrow service so business logic
// can be unit tested deterministically without a live PostgreSQL server.
type Store interface {
	// Users & Routing
	FindOrCreateContactUser(ctx context.Context, extID, name, email string) (UserRecord, error)
	GetUserByID(ctx context.Context, userID int) (UserRecord, error)
	FindLeastLoadedAgent(ctx context.Context) (*UserRecord, error)
	GetAIBotOrSystemUserID(ctx context.Context) (int, error)

	// Conversations & Messages
	EnsureDefaultEscrowInbox(ctx context.Context) (int, error)
	GetStatusIDByName(ctx context.Context, name string) (int, error)
	CreateConversation(ctx context.Context, contactID, inboxID, statusID int, assignedUserID *int, subject string, meta json.RawMessage) (ConversationRecord, error)
	GetConversationByUUID(ctx context.Context, uuid string) (ConversationRecord, error)
	UpdateConversationMeta(ctx context.Context, convID int64, meta json.RawMessage) error
	AssignConversationAgent(ctx context.Context, convID int64, agentID int) error
	UpdateConversationStatus(ctx context.Context, convID int64, statusID int) error
	InsertMessage(ctx context.Context, convID int64, msgType, status, contentType, content, textContent string, senderID int, senderType string, private bool, meta json.RawMessage) (RoomMessage, error)
	UpdateMessageMeta(ctx context.Context, messageID int64, meta json.RawMessage) error
	ListRecentMessages(ctx context.Context, convID int64, limit int) ([]RoomMessage, error)

	// Participants
	UpsertParticipant(ctx context.Context, convID int64, userID int, role string) (Participant, error)
	ListActiveParticipants(ctx context.Context, convID int64) ([]Participant, error)
	GetActiveParticipant(ctx context.Context, convID int64, userID int) (*Participant, error)
	SetParticipantMuted(ctx context.Context, convID int64, userID int, muted bool) error
	RemoveParticipant(ctx context.Context, convID int64, userID int) error

	// Escrow Rooms
	UpsertEscrowRoom(ctx context.Context, room EscrowRoom) (EscrowRoom, error)
	GetEscrowRoomByConvID(ctx context.Context, convID int64) (*EscrowRoom, error)
	GetEscrowRoomByOrderNo(ctx context.Context, orderNo string) (*EscrowRoom, error)
	UpdateEscrowStage(ctx context.Context, convID int64, stage int, contractNo *string) (EscrowRoom, error)
	UpdateEscrowHandoffSummary(ctx context.Context, convID int64, summary string) error
	UpdateEscrowSnapshot(ctx context.Context, convID int64, snapshot json.RawMessage) error
	ListTimeoutAlerts(ctx context.Context, thresholdMinutes int) ([]EscrowAlert, error)

	// Official CS Staff Identities
	FindStaffIdentity(ctx context.Context, code, qq, wx string) (*StaffIdentity, error)
	FindStaffByUserID(ctx context.Context, userID int) (*StaffIdentity, error)
	UpsertStaffIdentity(ctx context.Context, in UpsertStaffInput) (StaffIdentity, error)
	ListStaffIdentities(ctx context.Context) ([]StaffIdentity, error)

	// Knowledge Base lookup (L1 AI grounding)
	SearchKnowledgeSnippets(ctx context.Context, query string, limit int) ([]KnowledgeSnippet, error)
}

// SQLStore implements Store backed by PostgreSQL via sqlx.DB.
type SQLStore struct {
	db *sqlx.DB
}

// NewSQLStore constructs a PostgreSQL-backed escrow store.
func NewSQLStore(db *sqlx.DB) *SQLStore {
	return &SQLStore{db: db}
}

func splitDisplayName(name string) (string, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "游选用户", ""
	}
	parts := strings.Fields(name)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], strings.Join(parts[1:], " ")
}

func (s *SQLStore) FindOrCreateContactUser(ctx context.Context, extID, name, email string) (UserRecord, error) {
	extID = strings.TrimSpace(extID)
	email = strings.TrimSpace(email)
	var u UserRecord

	if extID != "" {
		err := s.db.GetContext(ctx, &u, `
			SELECT id, type::text AS type, first_name, COALESCE(last_name, '') AS last_name,
			       COALESCE(email, '') AS email, COALESCE(avatar_url, '') AS avatar_url,
			       availability_status::text AS availability_status
			FROM users
			WHERE type = 'contact' AND external_user_id = $1 AND deleted_at IS NULL
			LIMIT 1
		`, extID)
		if err == nil {
			return u, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return u, err
		}
	}

	if email != "" {
		err := s.db.GetContext(ctx, &u, `
			SELECT id, type::text AS type, first_name, COALESCE(last_name, '') AS last_name,
			       COALESCE(email, '') AS email, COALESCE(avatar_url, '') AS avatar_url,
			       availability_status::text AS availability_status
			FROM users
			WHERE type = 'contact' AND LOWER(email) = LOWER($1) AND deleted_at IS NULL
			LIMIT 1
		`, email)
		if err == nil {
			return u, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return u, err
		}
	}

	firstName, lastName := splitDisplayName(name)
	err := s.db.GetContext(ctx, &u, `
		INSERT INTO users (type, first_name, last_name, email, external_user_id, avatar_url, enabled)
		VALUES ('contact', $1, $2, NULLIF($3, ''), NULLIF($4, ''), '', TRUE)
		RETURNING id, type::text AS type, first_name, COALESCE(last_name, '') AS last_name,
		          COALESCE(email, '') AS email, COALESCE(avatar_url, '') AS avatar_url,
		          availability_status::text AS availability_status
	`, firstName, lastName, email, extID)
	return u, err
}

func (s *SQLStore) GetUserByID(ctx context.Context, userID int) (UserRecord, error) {
	var u UserRecord
	err := s.db.GetContext(ctx, &u, `
		SELECT id, type::text AS type, first_name, COALESCE(last_name, '') AS last_name,
		       COALESCE(email, '') AS email, COALESCE(avatar_url, '') AS avatar_url,
		       availability_status::text AS availability_status
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
	`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *SQLStore) FindLeastLoadedAgent(ctx context.Context) (*UserRecord, error) {
	var u UserRecord
	err := s.db.GetContext(ctx, &u, `
		SELECT u.id, u.type::text AS type, u.first_name, COALESCE(u.last_name, '') AS last_name,
		       COALESCE(u.email, '') AS email, COALESCE(u.avatar_url, '') AS avatar_url,
		       u.availability_status::text AS availability_status
		FROM users u
		LEFT JOIN conversations c
			ON c.assigned_user_id = u.id
		   AND c.resolved_at IS NULL
		   AND c.closed_at IS NULL
		WHERE u.type = 'agent'
		  AND u.enabled = TRUE
		  AND u.deleted_at IS NULL
		  AND COALESCE(u.email, '') != 'System'
		GROUP BY u.id
		ORDER BY
			CASE WHEN u.availability_status = 'online' THEN 0 ELSE 1 END ASC,
			COUNT(c.id) ASC,
			u.id ASC
		LIMIT 1
	`)
	if err == nil {
		return &u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// Fallback to any enabled agent (including System) so fresh deployments never fail handoff.
	err = s.db.GetContext(ctx, &u, `
		SELECT id, type::text AS type, first_name, COALESCE(last_name, '') AS last_name,
		       COALESCE(email, '') AS email, COALESCE(avatar_url, '') AS avatar_url,
		       availability_status::text AS availability_status
		FROM users
		WHERE type = 'agent' AND enabled = TRUE AND deleted_at IS NULL
		ORDER BY id ASC
		LIMIT 1
	`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *SQLStore) GetAIBotOrSystemUserID(ctx context.Context) (int, error) {
	var id int
	err := s.db.GetContext(ctx, &id, `
		SELECT id
		FROM users
		WHERE deleted_at IS NULL AND enabled = TRUE
		  AND (type = 'ai_assistant' OR email = 'System' OR type = 'agent')
		ORDER BY
			CASE
				WHEN type = 'ai_assistant' THEN 0
				WHEN email = 'System' THEN 1
				ELSE 2
			END ASC,
			id ASC
		LIMIT 1
	`)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *SQLStore) EnsureDefaultEscrowInbox(ctx context.Context) (int, error) {
	var id int
	err := s.db.GetContext(ctx, &id, `
		SELECT id
		FROM inboxes
		WHERE deleted_at IS NULL AND enabled = TRUE
		ORDER BY CASE WHEN channel = 'livechat' THEN 0 ELSE 1 END ASC, id ASC
		LIMIT 1
	`)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	err = s.db.GetContext(ctx, &id, `
		INSERT INTO inboxes (name, channel, enabled, config, "from", secret)
		VALUES ('游选一体化客服', 'livechat', TRUE, '{}'::jsonb, '', '')
		RETURNING id
	`)
	return id, err
}

func (s *SQLStore) GetStatusIDByName(ctx context.Context, name string) (int, error) {
	var id int
	err := s.db.GetContext(ctx, &id, `
		SELECT id FROM conversation_statuses WHERE LOWER(name) = LOWER($1) LIMIT 1
	`, name)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	err = s.db.GetContext(ctx, &id, `
		SELECT id FROM conversation_statuses ORDER BY CASE WHEN category = 'open' THEN 0 ELSE 1 END ASC, id ASC LIMIT 1
	`)
	return id, err
}

func (s *SQLStore) CreateConversation(ctx context.Context, contactID, inboxID, statusID int, assignedUserID *int, subject string, meta json.RawMessage) (ConversationRecord, error) {
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	var conv ConversationRecord
	err := s.db.GetContext(ctx, &conv, `
		INSERT INTO conversations (contact_id, inbox_id, status_id, assigned_user_id, subject, meta)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6)
		RETURNING id, uuid::text AS uuid, reference_number, contact_id, assigned_user_id, inbox_id, status_id,
		          COALESCE(subject, '') AS subject, meta, created_at, updated_at
	`, contactID, inboxID, statusID, assignedUserID, subject, []byte(meta))
	return conv, err
}

func (s *SQLStore) GetConversationByUUID(ctx context.Context, uuid string) (ConversationRecord, error) {
	var conv ConversationRecord
	err := s.db.GetContext(ctx, &conv, `
		SELECT c.id, c.uuid::text AS uuid, c.reference_number, c.contact_id, c.assigned_user_id,
		       c.inbox_id, c.status_id, COALESCE(cs.name, '') AS status_name,
		       COALESCE(c.subject, '') AS subject, c.meta, c.created_at, c.updated_at
		FROM conversations c
		LEFT JOIN conversation_statuses cs ON cs.id = c.status_id
		WHERE c.uuid::text = $1
		LIMIT 1
	`, uuid)
	if errors.Is(err, sql.ErrNoRows) {
		return conv, ErrNotFound
	}
	return conv, err
}

func (s *SQLStore) UpdateConversationMeta(ctx context.Context, convID int64, meta json.RawMessage) error {
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET meta = $2, updated_at = NOW() WHERE id = $1
	`, convID, []byte(meta))
	return err
}

func (s *SQLStore) AssignConversationAgent(ctx context.Context, convID int64, agentID int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET assigned_user_id = $2, updated_at = NOW() WHERE id = $1
	`, convID, agentID)
	return err
}

func (s *SQLStore) UpdateConversationStatus(ctx context.Context, convID int64, statusID int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET status_id = $2, updated_at = NOW() WHERE id = $1
	`, convID, statusID)
	return err
}

func (s *SQLStore) InsertMessage(ctx context.Context, convID int64, msgType, status, contentType, content, textContent string, senderID int, senderType string, private bool, meta json.RawMessage) (RoomMessage, error) {
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	if contentType == "" {
		contentType = "text"
	}
	if textContent == "" {
		textContent = content
	}

	var msg RoomMessage
	err := s.db.GetContext(ctx, &msg, `
		INSERT INTO conversation_messages
			(conversation_id, type, status, private, content_type, content, text_content, sender_id, sender_type, meta)
		VALUES
			($1, $2::message_type, $3::message_status, $4, $5::content_type, $6, $7, $8, $9::message_sender_type, $10)
		RETURNING id, uuid::text AS uuid, conversation_id, type::text AS type, status::text AS status,
		          private, COALESCE(content, '') AS content, COALESCE(text_content, '') AS text_content,
		          COALESCE(content_type::text, 'text') AS content_type, sender_id, sender_type::text AS sender_type,
		          COALESCE(meta, '{}'::jsonb) AS meta, created_at
	`, convID, msgType, status, private, contentType, content, textContent, senderID, senderType, []byte(meta))
	if err != nil {
		return msg, err
	}

	// Best-effort update of conversation preview fields so the inbox list stays fresh.
	_, _ = s.db.ExecContext(ctx, `
		UPDATE conversations
		SET last_message = $2,
		    last_message_at = $3,
		    last_message_sender = $4::message_sender_type,
		    last_message_sender_id = $5,
		    last_interaction = $2,
		    last_interaction_at = $3,
		    last_interaction_sender = $4::message_sender_type,
		    last_interaction_sender_id = $5,
		    updated_at = NOW()
		WHERE id = $1
	`, convID, truncateText(textContent, 240), msg.CreatedAt, senderType, senderID)

	if u, err := s.GetUserByID(ctx, senderID); err == nil {
		msg.SenderName = u.DisplayName()
	}
	msg.ExtractSenderRole()
	return msg, nil
}

func (s *SQLStore) UpdateMessageMeta(ctx context.Context, messageID int64, meta json.RawMessage) error {
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE conversation_messages
		SET meta = $2, updated_at = NOW()
		WHERE id = $1
	`, messageID, []byte(meta))
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) ListRecentMessages(ctx context.Context, convID int64, limit int) ([]RoomMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	rows := make([]RoomMessage, 0)
	err := s.db.SelectContext(ctx, &rows, `
		SELECT sub.id, sub.uuid, sub.conversation_id, sub.conversation_uuid, sub.type, sub.status,
		       sub.private, sub.content, sub.text_content, sub.content_type, sub.sender_id,
		       sub.sender_type, sub.sender_name, sub.meta, sub.created_at
		FROM (
			SELECT m.id, m.uuid::text AS uuid, m.conversation_id, c.uuid::text AS conversation_uuid,
			       m.type::text AS type, m.status::text AS status, m.private,
			       COALESCE(m.content, '') AS content, COALESCE(m.text_content, '') AS text_content,
			       COALESCE(m.content_type::text, 'text') AS content_type,
			       m.sender_id, m.sender_type::text AS sender_type,
			       TRIM(u.first_name || ' ' || COALESCE(u.last_name, '')) AS sender_name,
			       COALESCE(m.meta, '{}'::jsonb) AS meta, m.created_at
			FROM conversation_messages m
			INNER JOIN conversations c ON c.id = m.conversation_id
			LEFT JOIN users u ON u.id = m.sender_id
			WHERE m.conversation_id = $1 AND m.private = FALSE
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT $2
		) sub
		ORDER BY sub.created_at ASC, sub.id ASC
	`, convID, limit)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].ExtractSenderRole()
	}
	return rows, nil
}

func (s *SQLStore) UpsertParticipant(ctx context.Context, convID int64, userID int, role string) (Participant, error) {
	var p Participant
	err := s.db.GetContext(ctx, &p, `
		WITH upserted AS (
			INSERT INTO conversation_participants (conversation_id, user_id, role, is_muted, joined_at, left_at, updated_at)
			VALUES ($1, $2, $3, FALSE, NOW(), NULL, NOW())
			ON CONFLICT (conversation_id, user_id)
			DO UPDATE SET role = EXCLUDED.role, left_at = NULL, updated_at = NOW()
			RETURNING id, conversation_id, user_id, role, is_muted, joined_at, left_at
		)
		SELECT up.id, up.conversation_id, up.user_id, up.role, up.is_muted, up.joined_at, up.left_at,
		       u.first_name, COALESCE(u.last_name, '') AS last_name,
		       COALESCE(u.email, '') AS email, COALESCE(u.avatar_url, '') AS avatar_url,
		       u.availability_status::text AS availability_status
		FROM upserted up
		INNER JOIN users u ON u.id = up.user_id
	`, convID, userID, role)
	if err != nil {
		return p, err
	}
	p.PopulateDisplayName()
	return p, nil
}

func (s *SQLStore) ListActiveParticipants(ctx context.Context, convID int64) ([]Participant, error) {
	rows := make([]Participant, 0)
	err := s.db.SelectContext(ctx, &rows, `
		SELECT cp.id, cp.conversation_id, cp.user_id, cp.role, cp.is_muted, cp.joined_at, cp.left_at,
		       u.first_name, COALESCE(u.last_name, '') AS last_name,
		       COALESCE(u.email, '') AS email, COALESCE(u.avatar_url, '') AS avatar_url,
		       u.availability_status::text AS availability_status
		FROM conversation_participants cp
		INNER JOIN users u ON u.id = cp.user_id
		WHERE cp.conversation_id = $1 AND cp.left_at IS NULL
		ORDER BY cp.joined_at ASC, cp.id ASC
	`, convID)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].PopulateDisplayName()
	}
	return rows, nil
}

func (s *SQLStore) GetActiveParticipant(ctx context.Context, convID int64, userID int) (*Participant, error) {
	var p Participant
	err := s.db.GetContext(ctx, &p, `
		SELECT cp.id, cp.conversation_id, cp.user_id, cp.role, cp.is_muted, cp.joined_at, cp.left_at,
		       u.first_name, COALESCE(u.last_name, '') AS last_name,
		       COALESCE(u.email, '') AS email, COALESCE(u.avatar_url, '') AS avatar_url,
		       u.availability_status::text AS availability_status
		FROM conversation_participants cp
		INNER JOIN users u ON u.id = cp.user_id
		WHERE cp.conversation_id = $1 AND cp.user_id = $2 AND cp.left_at IS NULL
		LIMIT 1
	`, convID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.PopulateDisplayName()
	return &p, nil
}

func (s *SQLStore) SetParticipantMuted(ctx context.Context, convID int64, userID int, muted bool) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE conversation_participants
		SET is_muted = $3, updated_at = NOW()
		WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
	`, convID, userID, muted)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) RemoveParticipant(ctx context.Context, convID int64, userID int) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE conversation_participants
		SET left_at = NOW(), updated_at = NOW()
		WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
	`, convID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) UpsertEscrowRoom(ctx context.Context, room EscrowRoom) (EscrowRoom, error) {
	if len(room.Snapshot) == 0 {
		room.Snapshot = json.RawMessage(`{}`)
	}
	if room.EscrowStage == 0 {
		room.EscrowStage = StageLocked
	}
	var out EscrowRoom
	err := s.db.GetContext(ctx, &out, `
		INSERT INTO escrow_rooms
			(conversation_id, order_no, game_alias, product_id, product_code, price_cents, escrow_stage, contract_no, ai_handoff_summary, snapshot, updated_at)
		VALUES
			($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
		ON CONFLICT (conversation_id)
		DO UPDATE SET
			order_no = EXCLUDED.order_no,
			game_alias = EXCLUDED.game_alias,
			product_id = EXCLUDED.product_id,
			product_code = EXCLUDED.product_code,
			price_cents = EXCLUDED.price_cents,
			snapshot = EXCLUDED.snapshot,
			updated_at = NOW()
		WHERE escrow_rooms.order_no = EXCLUDED.order_no
		RETURNING conversation_id, order_no, game_alias, product_id, product_code, price_cents,
		          escrow_stage, contract_no, ai_handoff_summary, snapshot, updated_at
	`, room.ConversationID, room.OrderNo, room.GameAlias, room.ProductID, room.ProductCode,
		room.PriceCents, room.EscrowStage, room.ContractNo, room.AIHandoffSummary, []byte(room.Snapshot))
	if err != nil {
		return out, err
	}
	out.StageLabel = StageLabel(out.EscrowStage)
	out.ConversationUUID = room.ConversationUUID
	return out, nil
}

func (s *SQLStore) GetEscrowRoomByConvID(ctx context.Context, convID int64) (*EscrowRoom, error) {
	var room EscrowRoom
	err := s.db.GetContext(ctx, &room, `
		SELECT r.conversation_id, c.uuid::text AS conversation_uuid, r.order_no, r.game_alias,
		       r.product_id, r.product_code, r.price_cents, r.escrow_stage,
		       r.contract_no, r.ai_handoff_summary, r.snapshot, r.updated_at
		FROM escrow_rooms r
		INNER JOIN conversations c ON c.id = r.conversation_id
		WHERE r.conversation_id = $1
		LIMIT 1
	`, convID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	room.StageLabel = StageLabel(room.EscrowStage)
	return &room, nil
}

func (s *SQLStore) GetEscrowRoomByOrderNo(ctx context.Context, orderNo string) (*EscrowRoom, error) {
	var room EscrowRoom
	err := s.db.GetContext(ctx, &room, `
		SELECT r.conversation_id, c.uuid::text AS conversation_uuid, r.order_no, r.game_alias,
		       r.product_id, r.product_code, r.price_cents, r.escrow_stage,
		       r.contract_no, r.ai_handoff_summary, r.snapshot, r.updated_at
		FROM escrow_rooms r
		INNER JOIN conversations c ON c.id = r.conversation_id
		WHERE r.order_no = $1
		LIMIT 1
	`, orderNo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	room.StageLabel = StageLabel(room.EscrowStage)
	return &room, nil
}

func (s *SQLStore) UpdateEscrowStage(ctx context.Context, convID int64, stage int, contractNo *string) (EscrowRoom, error) {
	var room EscrowRoom
	err := s.db.GetContext(ctx, &room, `
		UPDATE escrow_rooms
		SET escrow_stage = $2,
		    contract_no = COALESCE($3, contract_no),
		    updated_at = NOW()
		WHERE conversation_id = $1
		RETURNING conversation_id, order_no, game_alias, product_id, product_code, price_cents,
		          escrow_stage, contract_no, ai_handoff_summary, snapshot, updated_at
	`, convID, stage, contractNo)
	if errors.Is(err, sql.ErrNoRows) {
		return room, ErrNotFound
	}
	if err != nil {
		return room, err
	}
	room.StageLabel = StageLabel(room.EscrowStage)
	return room, nil
}

func (s *SQLStore) UpdateEscrowHandoffSummary(ctx context.Context, convID int64, summary string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE escrow_rooms
		SET ai_handoff_summary = $2, updated_at = NOW()
		WHERE conversation_id = $1
	`, convID, summary)
	return err
}

func (s *SQLStore) UpdateEscrowSnapshot(ctx context.Context, convID int64, snapshot json.RawMessage) error {
	if len(snapshot) == 0 {
		snapshot = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE escrow_rooms
		SET snapshot = $2, updated_at = NOW()
		WHERE conversation_id = $1
	`, convID, []byte(snapshot))
	return err
}

func (s *SQLStore) ListTimeoutAlerts(ctx context.Context, thresholdMinutes int) ([]EscrowAlert, error) {
	if thresholdMinutes <= 0 {
		thresholdMinutes = 30
	}
	rows := make([]EscrowAlert, 0)
	err := s.db.SelectContext(ctx, &rows, `
		SELECT r.conversation_id,
		       c.uuid::text AS conversation_uuid,
		       r.order_no,
		       r.game_alias,
		       r.product_code,
		       r.price_cents,
		       r.escrow_stage,
		       FLOOR(EXTRACT(EPOCH FROM (NOW() - r.updated_at)) / 60)::int AS stuck_minutes,
		       c.assigned_user_id,
		       COALESCE(TRIM(u.first_name || ' ' || COALESCE(u.last_name, '')), '') AS assigned_agent_name,
		       r.updated_at
		FROM escrow_rooms r
		INNER JOIN conversations c ON c.id = r.conversation_id
		LEFT JOIN users u ON u.id = c.assigned_user_id
		WHERE r.escrow_stage IN (1, 2, 3, 4)
		  AND r.updated_at <= NOW() - make_interval(mins => $1)
		ORDER BY r.updated_at ASC
	`, thresholdMinutes)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].StageLabel = StageLabel(rows[i].EscrowStage)
	}
	return rows, nil
}

func (s *SQLStore) FindStaffIdentity(ctx context.Context, code, qq, wx string) (*StaffIdentity, error) {
	code = strings.TrimSpace(code)
	qq = strings.TrimSpace(qq)
	wx = strings.TrimSpace(wx)

	var st StaffIdentity
	var err error
	switch {
	case code != "":
		err = s.db.GetContext(ctx, &st, `
			SELECT id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
			FROM cs_staff_identities
			WHERE LOWER(staff_code) = LOWER($1)
			LIMIT 1
		`, code)
	case qq != "":
		err = s.db.GetContext(ctx, &st, `
			SELECT id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
			FROM cs_staff_identities
			WHERE qq_number = $1
			LIMIT 1
		`, qq)
	case wx != "":
		err = s.db.GetContext(ctx, &st, `
			SELECT id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
			FROM cs_staff_identities
			WHERE LOWER(wx_id) = LOWER($1)
			LIMIT 1
		`, wx)
	default:
		return nil, nil
	}

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *SQLStore) FindStaffByUserID(ctx context.Context, userID int) (*StaffIdentity, error) {
	var st StaffIdentity
	err := s.db.GetContext(ctx, &st, `
		SELECT id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
		FROM cs_staff_identities
		WHERE user_id = $1 AND is_active = TRUE
		ORDER BY id ASC
		LIMIT 1
	`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *SQLStore) UpsertStaffIdentity(ctx context.Context, in UpsertStaffInput) (StaffIdentity, error) {
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	var st StaffIdentity
	err := s.db.GetContext(ctx, &st, `
		INSERT INTO cs_staff_identities (user_id, staff_code, qq_number, wx_id, display_name, is_active)
		VALUES ($1, UPPER(TRIM($2)), NULLIF(TRIM($3), ''), NULLIF(TRIM($4), ''), TRIM($5), $6)
		ON CONFLICT (staff_code)
		DO UPDATE SET
			user_id = EXCLUDED.user_id,
			qq_number = EXCLUDED.qq_number,
			wx_id = EXCLUDED.wx_id,
			display_name = EXCLUDED.display_name,
			is_active = EXCLUDED.is_active
		RETURNING id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
	`, in.UserID, in.StaffCode, in.QQNumber, in.WXID, in.DisplayName, isActive)
	return st, err
}

func (s *SQLStore) ListStaffIdentities(ctx context.Context) ([]StaffIdentity, error) {
	rows := make([]StaffIdentity, 0)
	err := s.db.SelectContext(ctx, &rows, `
		SELECT id, user_id, staff_code, qq_number, wx_id, display_name, is_active, created_at
		FROM cs_staff_identities
		ORDER BY id ASC
	`)
	return rows, err
}

func (s *SQLStore) SearchKnowledgeSnippets(ctx context.Context, query string, limit int) ([]KnowledgeSnippet, error) {
	if limit <= 0 {
		limit = 3
	}
	query = strings.TrimSpace(query)
	rows := make([]KnowledgeSnippet, 0)
	if query == "" {
		err := s.db.SelectContext(ctx, &rows, `
			SELECT id, title, content
			FROM ai_knowledge_base
			WHERE enabled = TRUE
			ORDER BY updated_at DESC
			LIMIT $1
		`, limit)
		return rows, err
	}

	pattern := "%" + query + "%"
	err := s.db.SelectContext(ctx, &rows, `
		SELECT id, title, content
		FROM ai_knowledge_base
		WHERE enabled = TRUE
		  AND (title ILIKE $1 OR content ILIKE $1)
		ORDER BY updated_at DESC
		LIMIT $2
	`, pattern, limit)
	if err != nil || len(rows) > 0 {
		return rows, err
	}

	// Fallback: return top enabled snippets for general context grounding.
	err = s.db.SelectContext(ctx, &rows, `
		SELECT id, title, content
		FROM ai_knowledge_base
		WHERE enabled = TRUE
		ORDER BY updated_at DESC
		LIMIT $1
	`, limit)
	return rows, err
}

func truncateText(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return fmt.Sprintf("%s…", string(r[:maxRunes]))
}
