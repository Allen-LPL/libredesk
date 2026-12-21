// Package escrow implements multi-party C2C escrow rooms, structured transaction
// cards, AI-to-human handoff synthesis, copilot verification checklists, and
// official customer-service staff verification on top of LibreDesk.
package escrow

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Participant roles inside a unified conversation / 3-party escrow room.
const (
	RoleBuyer      = "buyer"
	RoleSeller     = "seller"
	RoleAgent      = "agent"
	RoleSupervisor = "supervisor"
	RoleAIBot      = "ai_bot"
)

// Escrow workflow stages (5-step state machine + terminal canceled state).
const (
	StageLocked   = 1 // 锁号
	StageVerify   = 2 // 验号
	StageRebind   = 3 // 换绑
	StageContract = 4 // 签约
	StagePayout   = 5 // 放款
	StageCanceled = 9 // 取消
)

// Allowed structured card types persisted in conversation_messages.meta.
const (
	CardTypeHandoffSummary = "yx_handoff_summary"
	CardTypeOrder          = "yx_order_card"
	CardTypeProduct        = "yx_product_card"
	CardTypeContract       = "yx_contract_card"
	CardTypeEval           = "yx_eval_card"
)

// Session operating modes stored in conversations.meta["yx_mode"].
const (
	SessionModeAI     = "ai"
	SessionModeHuman  = "human"
	SessionModeEscrow = "escrow"
)

// IsValidParticipantRole reports whether role is one of the 5 allowed participant roles.
func IsValidParticipantRole(role string) bool {
	switch role {
	case RoleBuyer, RoleSeller, RoleAgent, RoleSupervisor, RoleAIBot:
		return true
	default:
		return false
	}
}

// IsValidStage reports whether stage is a defined escrow stage.
func IsValidStage(stage int) bool {
	switch stage {
	case StageLocked, StageVerify, StageRebind, StageContract, StagePayout, StageCanceled:
		return true
	default:
		return false
	}
}

// StageLabel returns the Chinese display label for an escrow stage.
func StageLabel(stage int) string {
	switch stage {
	case StageLocked:
		return "锁号"
	case StageVerify:
		return "验号"
	case StageRebind:
		return "换绑"
	case StageContract:
		return "签约"
	case StagePayout:
		return "放款"
	case StageCanceled:
		return "取消"
	default:
		return "未知"
	}
}

// CanTransitionStage validates the 5-step escrow stage state machine.
// Active stages advance sequentially (1 -> 2 -> 3 -> 4 -> 5) and any active
// stage (1..4) may transition to StageCanceled (9). Terminal stages (5, 9)
// cannot transition further.
func CanTransitionStage(from, to int) bool {
	if !IsValidStage(from) || !IsValidStage(to) || from == to {
		return false
	}
	switch from {
	case StageLocked:
		return to == StageVerify || to == StageCanceled
	case StageVerify:
		return to == StageRebind || to == StageCanceled
	case StageRebind:
		return to == StageContract || to == StageCanceled
	case StageContract:
		return to == StagePayout || to == StageCanceled
	case StagePayout, StageCanceled:
		return false
	default:
		return false
	}
}

// IsValidCardType reports whether cardType is one of the 5 strongly-typed yx_* card types.
func IsValidCardType(cardType string) bool {
	switch cardType {
	case CardTypeHandoffSummary, CardTypeOrder, CardTypeProduct, CardTypeContract, CardTypeEval:
		return true
	default:
		return false
	}
}

// HandoffSummaryCard is the structured payload for yx_handoff_summary.
type HandoffSummaryCard struct {
	Summary            string   `json:"summary"`
	BuyerIntent        string   `json:"buyer_intent"`
	ProductCode        string   `json:"product_code"`
	KeyQuestions       []string `json:"key_questions"`
	RiskFlags          []string `json:"risk_flags"`
	RecommendedActions []string `json:"recommended_actions"`
}

// OrderCard is the structured payload for yx_order_card.
type OrderCard struct {
	OrderNo        string `json:"order_no"`
	ProductCode    string `json:"product_code"`
	Title          string `json:"title"`
	GameAlias      string `json:"game_alias"`
	PriceCents     int64  `json:"price_cents"`
	Stage          int    `json:"stage"`
	StageLabel     string `json:"stage_label,omitempty"`
	BuyerName      string `json:"buyer_name"`
	SellerName     string `json:"seller_name"`
	InsuranceLabel string `json:"insurance_label"`
}

// ProductCard is the structured payload for yx_product_card.
type ProductCard struct {
	ProductID   int64    `json:"product_id"`
	ProductCode string   `json:"product_code"`
	Title       string   `json:"title"`
	GameAlias   string   `json:"game_alias"`
	PriceCents  int64    `json:"price_cents"`
	ServerLabel string   `json:"server_label"`
	Highlights  []string `json:"highlights"`
	URL         string   `json:"url"`
	ValuePct    *float64 `json:"value_pct,omitempty"`
}

// ContractCard is the structured payload for yx_contract_card.
type ContractCard struct {
	ContractNo   string `json:"contract_no"`
	OrderNo      string `json:"order_no"`
	Status       string `json:"status"`
	BuyerSigned  bool   `json:"buyer_signed"`
	SellerSigned bool   `json:"seller_signed"`
	SignURL      string `json:"sign_url"`
}

// EvalCard is the structured payload for yx_eval_card.
type EvalCard struct {
	OrderNo   string `json:"order_no"`
	AgentName string `json:"agent_name"`
	StaffCode string `json:"staff_code"`
	Submitted bool   `json:"submitted"`
	Score     int    `json:"score"`
	Comment   string `json:"comment"`
}

// ValidateCard decodes and validates a structured card payload for one of the 5
// allowed yx_* card types. It returns the strongly-typed payload struct and a
// human-readable plaintext fallback suitable for conversation_messages.content.
func ValidateCard(cardType string, rawPayload json.RawMessage) (any, string, error) {
	if !IsValidCardType(cardType) {
		return nil, "", fmt.Errorf("unsupported card_type %q", cardType)
	}
	if len(strings.TrimSpace(string(rawPayload))) == 0 {
		return nil, "", fmt.Errorf("card payload is required for %s", cardType)
	}

	switch cardType {
	case CardTypeHandoffSummary:
		var c HandoffSummaryCard
		if err := json.Unmarshal(rawPayload, &c); err != nil {
			return nil, "", fmt.Errorf("invalid %s payload: %w", cardType, err)
		}
		c.Summary = strings.TrimSpace(c.Summary)
		if c.Summary == "" {
			return nil, "", fmt.Errorf("%s requires non-empty summary", cardType)
		}
		if c.KeyQuestions == nil {
			c.KeyQuestions = []string{}
		}
		if c.RiskFlags == nil {
			c.RiskFlags = []string{}
		}
		if c.RecommendedActions == nil {
			c.RecommendedActions = []string{}
		}
		text := fmt.Sprintf("[售前咨询概要] %s", c.Summary)
		return c, text, nil

	case CardTypeOrder:
		var c OrderCard
		if err := json.Unmarshal(rawPayload, &c); err != nil {
			return nil, "", fmt.Errorf("invalid %s payload: %w", cardType, err)
		}
		c.OrderNo = strings.TrimSpace(c.OrderNo)
		if c.OrderNo == "" {
			return nil, "", fmt.Errorf("%s requires order_no", cardType)
		}
		if c.PriceCents < 0 {
			return nil, "", fmt.Errorf("%s price_cents cannot be negative", cardType)
		}
		if c.Stage == 0 {
			c.Stage = StageLocked
		}
		if !IsValidStage(c.Stage) {
			return nil, "", fmt.Errorf("%s invalid stage %d", cardType, c.Stage)
		}
		c.StageLabel = StageLabel(c.Stage)
		text := fmt.Sprintf("[担保订单卡] 订单 %s · %s · ¥%.2f (%s)", c.OrderNo, c.Title, float64(c.PriceCents)/100.0, c.StageLabel)
		return c, text, nil

	case CardTypeProduct:
		var c ProductCard
		if err := json.Unmarshal(rawPayload, &c); err != nil {
			return nil, "", fmt.Errorf("invalid %s payload: %w", cardType, err)
		}
		c.ProductCode = strings.TrimSpace(c.ProductCode)
		c.Title = strings.TrimSpace(c.Title)
		if c.ProductCode == "" && c.ProductID <= 0 {
			return nil, "", fmt.Errorf("%s requires product_code or product_id", cardType)
		}
		if c.Title == "" {
			return nil, "", fmt.Errorf("%s requires title", cardType)
		}
		if c.PriceCents < 0 {
			return nil, "", fmt.Errorf("%s price_cents cannot be negative", cardType)
		}
		if c.Highlights == nil {
			c.Highlights = []string{}
		}
		text := fmt.Sprintf("[商品卡] %s (%s) · ¥%.2f", c.Title, c.ProductCode, float64(c.PriceCents)/100.0)
		return c, text, nil

	case CardTypeContract:
		var c ContractCard
		if err := json.Unmarshal(rawPayload, &c); err != nil {
			return nil, "", fmt.Errorf("invalid %s payload: %w", cardType, err)
		}
		c.ContractNo = strings.TrimSpace(c.ContractNo)
		c.OrderNo = strings.TrimSpace(c.OrderNo)
		if c.ContractNo == "" || c.OrderNo == "" {
			return nil, "", fmt.Errorf("%s requires contract_no and order_no", cardType)
		}
		if strings.TrimSpace(c.Status) == "" {
			c.Status = "pending"
		}
		text := fmt.Sprintf("[电子合同卡] 合同 %s (订单 %s) · 状态: %s", c.ContractNo, c.OrderNo, c.Status)
		return c, text, nil

	case CardTypeEval:
		var c EvalCard
		if err := json.Unmarshal(rawPayload, &c); err != nil {
			return nil, "", fmt.Errorf("invalid %s payload: %w", cardType, err)
		}
		c.OrderNo = strings.TrimSpace(c.OrderNo)
		if c.OrderNo == "" {
			return nil, "", fmt.Errorf("%s requires order_no", cardType)
		}
		if c.Score < 0 || c.Score > 5 {
			return nil, "", fmt.Errorf("%s score must be between 0 and 5", cardType)
		}
		text := fmt.Sprintf("[交易服务评价卡] 订单 %s · 专员 %s(%s)", c.OrderNo, c.AgentName, c.StaffCode)
		return c, text, nil

	default:
		return nil, "", fmt.Errorf("unsupported card_type %q", cardType)
	}
}

// BuildCardMeta encodes a validated card into the JSONB structure stored in
// conversation_messages.meta.
func BuildCardMeta(cardType string, payload any, extra map[string]any) (json.RawMessage, error) {
	meta := make(map[string]any, len(extra)+2)
	for k, v := range extra {
		meta[k] = v
	}
	meta["yx_card_type"] = cardType
	meta["yx_card_payload"] = payload
	b, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// Participant represents a member in conversation_participants enriched with user info.
type Participant struct {
	ID                 int64      `db:"id" json:"id"`
	ConversationID     int64      `db:"conversation_id" json:"conversation_id"`
	UserID             int        `db:"user_id" json:"user_id"`
	Role               string     `db:"role" json:"role"`
	IsMuted            bool       `db:"is_muted" json:"is_muted"`
	JoinedAt           time.Time  `db:"joined_at" json:"joined_at"`
	LeftAt             *time.Time `db:"left_at" json:"left_at,omitempty"`
	FirstName          string     `db:"first_name" json:"first_name"`
	LastName           string     `db:"last_name" json:"last_name"`
	DisplayName        string     `db:"-" json:"display_name"`
	Email              string     `db:"email" json:"email,omitempty"`
	AvatarURL          string     `db:"avatar_url" json:"avatar_url,omitempty"`
	AvailabilityStatus string     `db:"availability_status" json:"availability_status,omitempty"`
	Online             bool       `db:"-" json:"online"`
}

// PopulateDisplayName computes DisplayName from FirstName/LastName if empty.
func (p *Participant) PopulateDisplayName() {
	if p.DisplayName != "" {
		return
	}
	p.DisplayName = strings.TrimSpace(p.FirstName + " " + p.LastName)
	if p.DisplayName == "" {
		p.DisplayName = p.Email
	}
}

// EscrowRoom maps directly to the escrow_rooms table.
type EscrowRoom struct {
	ConversationID   int64           `db:"conversation_id" json:"conversation_id"`
	ConversationUUID string          `db:"conversation_uuid" json:"conversation_uuid,omitempty"`
	OrderNo          string          `db:"order_no" json:"order_no"`
	GameAlias        string          `db:"game_alias" json:"game_alias"`
	ProductID        int64           `db:"product_id" json:"product_id"`
	ProductCode      string          `db:"product_code" json:"product_code"`
	PriceCents       int64           `db:"price_cents" json:"price_cents"`
	EscrowStage      int             `db:"escrow_stage" json:"escrow_stage"`
	StageLabel       string          `db:"-" json:"stage_label"`
	ContractNo       *string         `db:"contract_no" json:"contract_no,omitempty"`
	AIHandoffSummary *string         `db:"ai_handoff_summary" json:"ai_handoff_summary,omitempty"`
	Snapshot         json.RawMessage `db:"snapshot" json:"snapshot"`
	UpdatedAt        time.Time       `db:"updated_at" json:"updated_at"`
}

// EscrowAlert describes an escrow room stuck beyond the timeout threshold.
type EscrowAlert struct {
	ConversationID    int64     `db:"conversation_id" json:"conversation_id"`
	ConversationUUID  string    `db:"conversation_uuid" json:"conversation_uuid"`
	OrderNo           string    `db:"order_no" json:"order_no"`
	GameAlias         string    `db:"game_alias" json:"game_alias"`
	ProductCode       string    `db:"product_code" json:"product_code"`
	PriceCents        int64     `db:"price_cents" json:"price_cents"`
	EscrowStage       int       `db:"escrow_stage" json:"escrow_stage"`
	StageLabel        string    `db:"-" json:"stage_label"`
	StuckMinutes      int       `db:"stuck_minutes" json:"stuck_minutes"`
	AssignedUserID    *int      `db:"assigned_user_id" json:"assigned_user_id,omitempty"`
	AssignedAgentName string    `db:"assigned_agent_name" json:"assigned_agent_name,omitempty"`
	UpdatedAt         time.Time `db:"updated_at" json:"updated_at"`
}

// StaffIdentity maps to cs_staff_identities.
type StaffIdentity struct {
	ID          int64     `db:"id" json:"id"`
	UserID      int       `db:"user_id" json:"user_id"`
	StaffCode   string    `db:"staff_code" json:"staff_code"`
	QQNumber    *string   `db:"qq_number" json:"qq_number,omitempty"`
	WXID        *string   `db:"wx_id" json:"wx_id,omitempty"`
	DisplayName string    `db:"display_name" json:"display_name"`
	IsActive    bool      `db:"is_active" json:"is_active"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
}

// StaffVerifyResult is returned by GET /api/v1/public/staff/verify.
type StaffVerifyResult struct {
	Verified    bool   `json:"verified"`
	StaffCode   string `json:"staff_code,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	QQNumber    string `json:"qq_number,omitempty"`
	WXID        string `json:"wx_id,omitempty"`
	IsActive    bool   `json:"is_active"`
	WarningTip  string `json:"warning_tip"`
}

// ProductContext carries product metadata injected via context_link from youxi-web-v3.
type ProductContext struct {
	ProductID      int64          `json:"product_id,omitempty"`
	ProductCode    string         `json:"product_code,omitempty"`
	Title          string         `json:"title,omitempty"`
	GameAlias      string         `json:"game_alias,omitempty"`
	PriceCents     int64          `json:"price_cents,omitempty"`
	ServerLabel    string         `json:"server_label,omitempty"`
	Highlights     []string       `json:"highlights,omitempty"`
	InsuranceLabel string         `json:"insurance_label,omitempty"`
	URL            string         `json:"url,omitempty"`
	ValuePct       *float64       `json:"value_pct,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

// RoomMessage represents a message returned in escrow/public session payloads.
type RoomMessage struct {
	ID               int64           `db:"id" json:"id"`
	UUID             string          `db:"uuid" json:"uuid"`
	ConversationID   int64           `db:"conversation_id" json:"conversation_id"`
	ConversationUUID string          `db:"conversation_uuid" json:"conversation_uuid,omitempty"`
	Type             string          `db:"type" json:"type"`
	Status           string          `db:"status" json:"status"`
	Private          bool            `db:"private" json:"private"`
	Content          string          `db:"content" json:"content"`
	TextContent      string          `db:"text_content" json:"text_content"`
	ContentType      string          `db:"content_type" json:"content_type"`
	SenderID         int             `db:"sender_id" json:"sender_id"`
	SenderType       string          `db:"sender_type" json:"sender_type"`
	SenderName       string          `db:"sender_name" json:"sender_name,omitempty"`
	SenderRole       string          `db:"-" json:"sender_role,omitempty"`
	Meta             json.RawMessage `db:"meta" json:"meta"`
	CreatedAt        time.Time       `db:"created_at" json:"created_at"`
}

// ExtractSenderRole reads yx_sender_role from Meta or falls back to SenderType.
func (m *RoomMessage) ExtractSenderRole() {
	if m.SenderRole != "" {
		return
	}
	if len(m.Meta) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(m.Meta, &meta); err == nil {
			if role, ok := meta["yx_sender_role"].(string); ok && role != "" {
				m.SenderRole = role
				return
			}
		}
	}
	if m.SenderType == "contact" {
		m.SenderRole = RoleBuyer
	} else {
		m.SenderRole = RoleAgent
	}
}

// UserRecord is a lightweight user projection used by escrow store operations.
type UserRecord struct {
	ID                 int    `db:"id" json:"id"`
	Type               string `db:"type" json:"type"`
	FirstName          string `db:"first_name" json:"first_name"`
	LastName           string `db:"last_name" json:"last_name"`
	Email              string `db:"email" json:"email"`
	AvatarURL          string `db:"avatar_url" json:"avatar_url"`
	AvailabilityStatus string `db:"availability_status" json:"availability_status"`
}

// DisplayName returns a formatted full name for UserRecord.
func (u UserRecord) DisplayName() string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		return u.Email
	}
	return name
}

// ConversationRecord is a lightweight conversation projection for escrow operations.
type ConversationRecord struct {
	ID              int64           `db:"id" json:"id"`
	UUID            string          `db:"uuid" json:"uuid"`
	ReferenceNumber string          `db:"reference_number" json:"reference_number"`
	ContactID       int             `db:"contact_id" json:"contact_id"`
	AssignedUserID  *int            `db:"assigned_user_id" json:"assigned_user_id,omitempty"`
	InboxID         int             `db:"inbox_id" json:"inbox_id"`
	StatusID        int             `db:"status_id" json:"status_id"`
	StatusName      string          `db:"status_name" json:"status_name,omitempty"`
	Subject         string          `db:"subject" json:"subject"`
	Meta            json.RawMessage `db:"meta" json:"meta"`
	CreatedAt       time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time       `db:"updated_at" json:"updated_at"`
}

// KnowledgeSnippet is a lightweight KB item used to ground L1 AI responses.
type KnowledgeSnippet struct {
	ID      int    `db:"id" json:"id"`
	Title   string `db:"title" json:"title"`
	Content string `db:"content" json:"content"`
}

// ChecklistItem is one verification step inside the AI copilot inspection checklist.
type ChecklistItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Required bool   `json:"required"`
	Hint     string `json:"hint"`
}

// ReplyDraft is a stage-aware suggested quick reply for the escrow agent.
type ReplyDraft struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Tone    string `json:"tone"`
	Content string `json:"content"`
}

// CopilotPack bundles stage-aware 验号清单 and quick-reply drafts for the agent sidebar.
type CopilotPack struct {
	Stage       int             `json:"stage"`
	StageLabel  string          `json:"stage_label"`
	GameAlias   string          `json:"game_alias,omitempty"`
	ProductCode string          `json:"product_code,omitempty"`
	Checklist   []ChecklistItem `json:"checklist"`
	ReplyDrafts []ReplyDraft    `json:"reply_drafts"`
	RiskTips    []string        `json:"risk_tips"`
}

// --- Service Input / Output DTOs ---

type PartyInput struct {
	UserID         int    `json:"user_id,omitempty"`
	ExternalUserID string `json:"external_user_id,omitempty"`
	Name           string `json:"name,omitempty"`
	Email          string `json:"email,omitempty"`
}

type CreateEscrowRoomInput struct {
	ConversationUUID string          `json:"conversation_uuid,omitempty"`
	OrderNo          string          `json:"order_no"`
	GameAlias        string          `json:"game_alias"`
	ProductID        int64           `json:"product_id"`
	ProductCode      string          `json:"product_code"`
	Title            string          `json:"title"`
	PriceCents       int64           `json:"price_cents"`
	InsuranceLabel   string          `json:"insurance_label,omitempty"`
	Buyer            PartyInput      `json:"buyer"`
	Seller           PartyInput      `json:"seller"`
	AgentID          int             `json:"agent_id,omitempty"`
	SupervisorID     int             `json:"supervisor_id,omitempty"`
	Snapshot         json.RawMessage `json:"snapshot,omitempty"`
}

type EscrowRoomDetail struct {
	ConversationUUID  string        `json:"conversation_uuid"`
	ConversationID    int64         `json:"conversation_id"`
	ReferenceNumber   string        `json:"reference_number,omitempty"`
	Status            string        `json:"status,omitempty"`
	Mode              string        `json:"mode"`
	AssignedUserID    *int          `json:"assigned_user_id,omitempty"`
	AssignedAgentName string        `json:"assigned_agent_name,omitempty"`
	Room              *EscrowRoom   `json:"room,omitempty"`
	Participants      []Participant `json:"participants"`
	OrderCardMessage  *RoomMessage  `json:"order_card_message,omitempty"`
}

type HandoffToEscrowInput struct {
	TargetMode       string          `json:"target_mode,omitempty"`
	ConversationUUID string          `json:"conversation_uuid"`
	Reason           string          `json:"reason,omitempty"`
	OrderNo          string          `json:"order_no,omitempty"`
	GameAlias        string          `json:"game_alias,omitempty"`
	ProductID        int64           `json:"product_id,omitempty"`
	ProductCode      string          `json:"product_code,omitempty"`
	Title            string          `json:"title,omitempty"`
	PriceCents       int64           `json:"price_cents,omitempty"`
	InsuranceLabel   string          `json:"insurance_label,omitempty"`
	Seller           *PartyInput     `json:"seller,omitempty"`
	PreferredAgentID int             `json:"preferred_agent_id,omitempty"`
	Snapshot         json.RawMessage `json:"snapshot,omitempty"`
}

type HandoffToEscrowResult struct {
	ConversationUUID string             `json:"conversation_uuid"`
	Mode             string             `json:"mode"`
	AssignedAgent    *UserRecord        `json:"assigned_agent,omitempty"`
	HandoffCard      HandoffSummaryCard `json:"handoff_card"`
	CardMessage      *RoomMessage       `json:"card_message,omitempty"`
	Room             *EscrowRoom        `json:"room,omitempty"`
	Participants     []Participant      `json:"participants"`
	Copilot          CopilotPack        `json:"copilot"`
}

type AdvanceStageInput struct {
	Stage      int    `json:"stage"`
	Note       string `json:"note,omitempty"`
	ContractNo string `json:"contract_no,omitempty"`
	ActorID    int    `json:"-"`
}

type AdvanceStageResult struct {
	Room           *EscrowRoom  `json:"room"`
	AuditMessage   *RoomMessage `json:"audit_message"`
	EvalCardMsg    *RoomMessage `json:"eval_card_message,omitempty"`
	PreviousStage  int          `json:"previous_stage"`
	CurrentStage   int          `json:"current_stage"`
	StageLabel     string       `json:"stage_label"`
}

type SendCardInput struct {
	CardType   string          `json:"card_type"`
	Payload    json.RawMessage `json:"payload"`
	SenderID   int             `json:"-"`
	SenderRole string          `json:"sender_role,omitempty"`
}

type AddParticipantInput struct {
	UserID         int    `json:"user_id,omitempty"`
	ExternalUserID string `json:"external_user_id,omitempty"`
	Name           string `json:"name,omitempty"`
	Email          string `json:"email,omitempty"`
	Role           string `json:"role"`
	ActorID        int    `json:"-"`
}

type TransferRoomInput struct {
	FromAgentID   int    `json:"from_agent_id,omitempty"`
	TargetAgentID int    `json:"target_agent_id"`
	AgentID       int    `json:"agent_id,omitempty"`
	Note          string `json:"note,omitempty"`
	ActorID       int    `json:"-"`
}

type UpsertStaffInput struct {
	UserID      int    `json:"user_id"`
	StaffCode   string `json:"staff_code"`
	QQNumber    string `json:"qq_number,omitempty"`
	WXID        string `json:"wx_id,omitempty"`
	DisplayName string `json:"display_name"`
	IsActive    *bool  `json:"is_active,omitempty"`
}

type PublicSessionInput struct {
	ConversationUUID string          `json:"conversation_uuid,omitempty"`
	BuyerExternalID  string          `json:"buyer_external_id,omitempty"`
	BuyerName        string          `json:"buyer_name,omitempty"`
	BuyerEmail       string          `json:"buyer_email,omitempty"`
	ContextLink      *ProductContext `json:"context_link,omitempty"`
	InitialQuestion  string          `json:"initial_question,omitempty"`
}

type PublicSessionMessageInput struct {
	Content          string `json:"content"`
	SenderName       string `json:"sender_name,omitempty"`
	SenderExternalID string `json:"sender_external_id,omitempty"`
	SenderRole       string `json:"sender_role,omitempty"`
}

type PublicSessionState struct {
	ConversationUUID string          `json:"conversation_uuid"`
	ConversationID   int64           `json:"conversation_id"`
	Mode             string          `json:"mode"`
	BuyerUserID      int             `json:"buyer_user_id"`
	ContextLink      *ProductContext `json:"context_link,omitempty"`
	Room             *EscrowRoom     `json:"room,omitempty"`
	Participants     []Participant   `json:"participants"`
	Messages         []RoomMessage   `json:"messages"`
	AIReply          *RoomMessage    `json:"ai_reply,omitempty"`
	Evaluation       *EvalRecord     `json:"evaluation,omitempty"`
}

type PublicSessionMessageResult struct {
	Mode    string       `json:"mode"`
	Message *RoomMessage `json:"message"`
	AIReply *RoomMessage `json:"ai_reply,omitempty"`
}

// EvalRecord stores a persisted buyer satisfaction rating for a support/escrow session.
type EvalRecord struct {
	OrderNo     string `json:"order_no,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
	StaffCode   string `json:"staff_code,omitempty"`
	Score       int    `json:"score"`
	Comment     string `json:"comment,omitempty"`
	Submitted   bool   `json:"submitted"`
	SubmittedAt string `json:"submitted_at"`
}

type PublicEvaluateInput struct {
	Score     int    `json:"score"`
	Rating    int    `json:"rating,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Feedback  string `json:"feedback,omitempty"`
	OrderNo   string `json:"order_no,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
	StaffCode string `json:"staff_code,omitempty"`
}

type PublicEvaluateResult struct {
	ConversationUUID string       `json:"conversation_uuid"`
	Evaluation       EvalRecord   `json:"evaluation"`
	CardMessage      *RoomMessage `json:"card_message,omitempty"`
}

// OpenParticipantMessageInput delivers an authenticated participant message
// (e.g. seller or buyer routed by the trade backend / JWT bridge) into an
// active 3-party escrow room with true participant attribution.
type OpenParticipantMessageInput struct {
	SenderRole   string `json:"sender_role"`
	SenderUserID int    `json:"sender_user_id,omitempty"`
	Content      string `json:"content"`
}
