package escrow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/zerodha/logf"
)

// AICompleter matches *ai.Manager.CompletionRaw so optional LLM synthesis can be
// plugged in without coupling to a live API key.
type AICompleter interface {
	CompletionRaw(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// Service coordinates multi-party escrow rooms, AI handoff, structured cards,
// copilot packs, staff verification, and public unified support sessions.
type Service struct {
	store Store
	hub   *ws.Hub
	ai    AICompleter
	lo    *logf.Logger
}

// NewService creates a new escrow Service.
func NewService(store Store, hub *ws.Hub, ai AICompleter, lo *logf.Logger) *Service {
	return &Service{
		store: store,
		hub:   hub,
		ai:    ai,
		lo:    lo,
	}
}

// CreateEscrowRoom creates (or returns existing idempotently by order_no) a
// 3-party escrow room with buyer, seller, agent, and optional supervisor, pushes
// the initial yx_order_card, and fans out via WebSocket.
func (s *Service) CreateEscrowRoom(ctx context.Context, in CreateEscrowRoomInput) (*EscrowRoomDetail, error) {
	in.OrderNo = strings.TrimSpace(in.OrderNo)
	in.GameAlias = normalizeGameAlias(in.GameAlias)
	in.ProductCode = strings.TrimSpace(in.ProductCode)
	in.Title = strings.TrimSpace(in.Title)
	if in.OrderNo == "" {
		return nil, envelope.NewError(envelope.InputError, "order_no is required", nil)
	}
	if in.ProductCode == "" {
		in.ProductCode = fmt.Sprintf("P-%d", in.ProductID)
	}
	if in.PriceCents < 0 {
		return nil, envelope.NewError(envelope.InputError, "price_cents cannot be negative", nil)
	}

	// Idempotent lookup by order_no.
	if existing, err := s.store.GetEscrowRoomByOrderNo(ctx, in.OrderNo); err != nil {
		return nil, wrapStoreErr(err)
	} else if existing != nil && existing.ConversationUUID != "" {
		return s.GetEscrowRoomDetail(ctx, existing.ConversationUUID)
	}

	buyer, err := s.resolvePartyUser(ctx, in.Buyer, "买家")
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	seller, err := s.resolvePartyUser(ctx, in.Seller, "卖家")
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	var conv ConversationRecord
	if in.ConversationUUID != "" {
		conv, err = s.store.GetConversationByUUID(ctx, in.ConversationUUID)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		product := extractProductContext(conv.Meta)
		if conv.ContactID != buyer.ID || product == nil || product.ProductID != in.ProductID ||
			product.ProductCode != in.ProductCode || product.PriceCents != in.PriceCents || normalizeGameAlias(product.GameAlias) != in.GameAlias {
			return nil, envelope.NewError(envelope.InputError, "order does not match the inquiry", nil)
		}
		existing, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		if existing != nil {
			return nil, envelope.NewError(envelope.InputError, "conversation already has a room", nil)
		}
		if conv.AssignedUserID != nil {
			in.AgentID = *conv.AssignedUserID
		}
	}

	var agent *UserRecord
	if in.AgentID > 0 {
		u, err := s.store.GetUserByID(ctx, in.AgentID)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		agent = &u
	} else {
		agent, err = s.store.FindLeastLoadedAgent(ctx)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	inboxID, err := s.store.EnsureDefaultEscrowInbox(ctx)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	statusID, err := s.store.GetStatusIDByName(ctx, "Open")
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	var assignedUserID *int
	if agent != nil {
		id := agent.ID
		assignedUserID = &id
	}

	subject := fmt.Sprintf("群 %s · %s", in.OrderNo, in.ProductCode)
	if in.Title != "" {
		subject = fmt.Sprintf("群 %s · %s", in.OrderNo, truncateText(in.Title, 60))
	}

	convMetaMap := map[string]any{
		"yx_mode":          SessionModeEscrow,
		"yx_order_no":      in.OrderNo,
		"yx_product_code":  in.ProductCode,
		"yx_game_alias":    in.GameAlias,
		"yx_insurance":     in.InsuranceLabel,
		"yx_context_link": ProductContext{
			ProductID:      in.ProductID,
			ProductCode:    in.ProductCode,
			Title:          in.Title,
			GameAlias:      in.GameAlias,
			PriceCents:     in.PriceCents,
			InsuranceLabel: in.InsuranceLabel,
		},
	}
	convMeta := mergeConvMeta(conv.Meta, convMetaMap)
	if conv.ID == 0 {
		conv, err = s.store.CreateConversation(ctx, buyer.ID, inboxID, statusID, assignedUserID, subject, convMeta)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	snapshot := in.Snapshot
	if len(strings.TrimSpace(string(snapshot))) == 0 {
		snapshot, _ = json.Marshal(map[string]any{
			"title":           in.Title,
			"buyer_name":      buyer.DisplayName(),
			"seller_name":     seller.DisplayName(),
			"insurance_label": in.InsuranceLabel,
		})
	}

	room, err := s.store.UpsertEscrowRoom(ctx, EscrowRoom{
		ConversationID:   conv.ID,
		ConversationUUID: conv.UUID,
		OrderNo:          in.OrderNo,
		GameAlias:        in.GameAlias,
		ProductID:        in.ProductID,
		ProductCode:      in.ProductCode,
		PriceCents:       in.PriceCents,
		EscrowStage:      StageLocked,
		Snapshot:         snapshot,
	})
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	if in.ConversationUUID != "" {
		if err := s.store.UpdateConversationMeta(ctx, conv.ID, convMeta); err != nil {
			return nil, wrapStoreErr(err)
		}
		if agent != nil {
			if err := s.store.AssignConversationAgent(ctx, conv.ID, agent.ID); err != nil {
				return nil, wrapStoreErr(err)
			}
		}
	}

	if in.ConversationUUID != "" {
		if err := s.removeAIFromParticipants(ctx, conv.ID); err != nil {
			return nil, err
		}
	}

	// Register multi-party participants: buyer, seller, agent, optional supervisor.
	if _, err := s.store.UpsertParticipant(ctx, conv.ID, buyer.ID, RoleBuyer); err != nil {
		return nil, wrapStoreErr(err)
	}
	if seller.ID != buyer.ID {
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, seller.ID, RoleSeller); err != nil {
			return nil, wrapStoreErr(err)
		}
	}
	if agent != nil {
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, agent.ID, RoleAgent); err != nil {
			return nil, wrapStoreErr(err)
		}
	}
	if in.SupervisorID > 0 {
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, in.SupervisorID, RoleSupervisor); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	// Push initial yx_order_card into the conversation stream.
	senderID := buyer.ID
	senderType := "agent"
	if agent != nil {
		senderID = agent.ID
	} else if sysID, err := s.store.GetAIBotOrSystemUserID(ctx); err == nil && sysID > 0 {
		senderID = sysID
	} else {
		senderType = "contact"
	}

	orderCard := OrderCard{
		OrderNo:        in.OrderNo,
		ProductCode:    in.ProductCode,
		Title:          firstNonEmpty(in.Title, fmt.Sprintf("%s 账号 #%s", gameDisplayName(in.GameAlias), in.ProductCode)),
		GameAlias:      in.GameAlias,
		PriceCents:     in.PriceCents,
		Stage:          StageLocked,
		StageLabel:     StageLabel(StageLocked),
		BuyerName:      buyer.DisplayName(),
		SellerName:     seller.DisplayName(),
		InsuranceLabel: firstNonEmpty(in.InsuranceLabel, "平台永久包赔可选"),
	}
	rawCard, _ := json.Marshal(orderCard)
	validated, fallbackText, err := ValidateCard(CardTypeOrder, rawCard)
	if err != nil {
		return nil, envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	cardMeta, err := BuildCardMeta(CardTypeOrder, validated, map[string]any{
		"yx_sender_role": RoleAgent,
		"yx_order_no":    in.OrderNo,
	})
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, err.Error(), nil)
	}
	orderMsg, err := s.store.InsertMessage(ctx, conv.ID, "outgoing", "sent", "text", fallbackText, fallbackText, senderID, senderType, false, cardMeta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	orderMsg.ConversationUUID = conv.UUID

	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s.hydrateParticipantOnline(participants)

	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowCard, map[string]any{
		"card_type": CardTypeOrder,
		"message":   orderMsg,
		"room":      room,
	})

	detail := &EscrowRoomDetail{
		ConversationUUID: conv.UUID,
		ConversationID:   conv.ID,
		ReferenceNumber:  conv.ReferenceNumber,
		Status:           firstNonEmpty(conv.StatusName, "Open"),
		Mode:             SessionModeEscrow,
		AssignedUserID:   assignedUserID,
		Room:             &room,
		Participants:     participants,
		OrderCardMessage: &orderMsg,
	}
	if agent != nil {
		detail.AssignedAgentName = agent.DisplayName()
	}
	return detail, nil
}

// GetEscrowRoomDetail returns the escrow room, active participants, and assignment state.
func (s *Service) GetEscrowRoomDetail(ctx context.Context, convUUID string) (*EscrowRoomDetail, error) {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s.hydrateParticipantOnline(participants)

	mode := extractSessionMode(conv.Meta, room != nil, conv.AssignedUserID != nil)
	detail := &EscrowRoomDetail{
		ConversationUUID: conv.UUID,
		ConversationID:   conv.ID,
		ReferenceNumber:  conv.ReferenceNumber,
		Status:           conv.StatusName,
		Mode:             mode,
		AssignedUserID:   conv.AssignedUserID,
		Room:             room,
		Participants:     participants,
	}
	if conv.AssignedUserID != nil {
		if u, err := s.store.GetUserByID(ctx, *conv.AssignedUserID); err == nil {
			detail.AssignedAgentName = u.DisplayName()
		}
	}
	return detail, nil
}

// HandoffToEscrow synthesizes a structured yx_handoff_summary card from recent
// conversation history, auto-assigns the least-loaded agent, creates/updates the
// escrow_rooms row when order/product info is available, optionally joins the
// seller, broadcasts via WS, and returns the agent copilot pack.
func (s *Service) HandoffToEscrow(ctx context.Context, in HandoffToEscrowInput) (*HandoffToEscrowResult, error) {
	conv, err := s.store.GetConversationByUUID(ctx, in.ConversationUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	msgs, err := s.store.ListRecentMessages(ctx, conv.ID, 30)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	// Legacy callers omit target_mode and infer escrow from the product.
	humanOnly := in.TargetMode == SessionModeHuman
	if !humanOnly && in.TargetMode != "" && in.TargetMode != SessionModeEscrow {
		return nil, envelope.NewError(envelope.InputError, "invalid target_mode", nil)
	}
	if humanOnly && room != nil {
		return nil, envelope.NewError(envelope.InputError, "已有群，无法转为一对一会话", nil)
	}

	prodCtx := extractProductContext(conv.Meta)
	if in.ProductCode != "" || in.GameAlias != "" || in.Title != "" || in.PriceCents > 0 || in.ProductID > 0 {
		if prodCtx == nil {
			prodCtx = &ProductContext{}
		}
		if in.ProductID > 0 {
			prodCtx.ProductID = in.ProductID
		}
		if in.ProductCode != "" {
			prodCtx.ProductCode = in.ProductCode
		}
		if in.GameAlias != "" {
			prodCtx.GameAlias = in.GameAlias
		}
		if in.Title != "" {
			prodCtx.Title = in.Title
		}
		if in.PriceCents > 0 {
			prodCtx.PriceCents = in.PriceCents
		}
		if in.InsuranceLabel != "" {
			prodCtx.InsuranceLabel = in.InsuranceLabel
		}
	}

	// Ensure escrow_rooms exists if order or product details were provided or already in context.
	if !humanOnly && room == nil && (strings.TrimSpace(in.OrderNo) != "" || (prodCtx != nil && (prodCtx.ProductCode != "" || prodCtx.ProductID > 0))) {
		orderNo := strings.TrimSpace(in.OrderNo)
		if orderNo == "" {
			short := conv.UUID
			if len(short) > 8 {
				short = short[:8]
			}
			orderNo = fmt.Sprintf("YX-INQ-%s", strings.ToUpper(short))
		}
		gameAlias := "generic"
		productID := in.ProductID
		productCode := strings.TrimSpace(in.ProductCode)
		priceCents := in.PriceCents
		if prodCtx != nil {
			if prodCtx.GameAlias != "" {
				gameAlias = normalizeGameAlias(prodCtx.GameAlias)
			}
			if productID == 0 {
				productID = prodCtx.ProductID
			}
			if productCode == "" {
				productCode = prodCtx.ProductCode
			}
			if priceCents == 0 {
				priceCents = prodCtx.PriceCents
			}
		}
		gameAlias = normalizeGameAlias(gameAlias)
		if productCode == "" {
			productCode = fmt.Sprintf("P-%d", productID)
		}
		snapshot := in.Snapshot
		if len(strings.TrimSpace(string(snapshot))) == 0 && prodCtx != nil {
			snapshot, _ = json.Marshal(prodCtx)
		}
		createdRoom, err := s.store.UpsertEscrowRoom(ctx, EscrowRoom{
			ConversationID:   conv.ID,
			ConversationUUID: conv.UUID,
			OrderNo:          orderNo,
			GameAlias:        gameAlias,
			ProductID:        productID,
			ProductCode:      productCode,
			PriceCents:       priceCents,
			EscrowStage:      StageLocked,
			Snapshot:         snapshot,
		})
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		room = &createdRoom
	}

	// Synthesize structured handoff summary card (LLM with deterministic fallback).
	handoffCard := s.SynthesizeHandoffSummary(ctx, msgs, prodCtx, in.Reason)

	// Assign least-loaded agent (or preferred agent).
	var agent *UserRecord
	if in.PreferredAgentID > 0 {
		if u, err := s.store.GetUserByID(ctx, in.PreferredAgentID); err == nil {
			agent = &u
		}
	}
	if agent == nil && conv.AssignedUserID != nil && *conv.AssignedUserID > 0 {
		if u, err := s.store.GetUserByID(ctx, *conv.AssignedUserID); err == nil {
			agent = &u
		}
	}
	if agent == nil {
		agent, err = s.store.FindLeastLoadedAgent(ctx)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	if agent != nil {
		if err := s.store.AssignConversationAgent(ctx, conv.ID, agent.ID); err != nil {
			return nil, wrapStoreErr(err)
		}
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, agent.ID, RoleAgent); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	if err := s.removeAIFromParticipants(ctx, conv.ID); err != nil {
		return nil, err
	}

	// Ensure buyer is registered as participant.
	if conv.ContactID > 0 {
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, conv.ContactID, RoleBuyer); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	// Optionally join seller into the 3-party room.
	if !humanOnly && in.Seller != nil && (in.Seller.UserID > 0 || in.Seller.ExternalUserID != "" || in.Seller.Name != "" || in.Seller.Email != "") {
		seller, err := s.resolvePartyUser(ctx, *in.Seller, "卖家")
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		if _, err := s.store.UpsertParticipant(ctx, conv.ID, seller.ID, RoleSeller); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	// Update conversation status to Open & mode in meta.
	targetMode := SessionModeHuman
	if room != nil {
		targetMode = SessionModeEscrow
		if err := s.store.UpdateEscrowHandoffSummary(ctx, conv.ID, handoffCard.Summary); err != nil {
			return nil, wrapStoreErr(err)
		}
		summaryCopy := handoffCard.Summary
		room.AIHandoffSummary = &summaryCopy
	}
	if openStatusID, err := s.store.GetStatusIDByName(ctx, "Open"); err == nil && openStatusID > 0 {
		_ = s.store.UpdateConversationStatus(ctx, conv.ID, openStatusID)
	}
	updatedMeta := mergeConvMeta(conv.Meta, map[string]any{
		"yx_mode":        targetMode,
		"yx_handed_off":  true,
		"yx_handoff_at":  time.Now().UTC().Format(time.RFC3339),
		"yx_context_link": prodCtx,
	})
	if err := s.store.UpdateConversationMeta(ctx, conv.ID, updatedMeta); err != nil {
		return nil, wrapStoreErr(err)
	}

	// Persist yx_handoff_summary structured card in conversation_messages.
	botID, err := s.store.GetAIBotOrSystemUserID(ctx)
	if err != nil || botID <= 0 {
		if agent != nil {
			botID = agent.ID
		} else {
			botID = conv.ContactID
		}
	}
	rawCard, _ := json.Marshal(handoffCard)
	validatedCard, fallbackText, err := ValidateCard(CardTypeHandoffSummary, rawCard)
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, err.Error(), nil)
	}
	cardMeta, err := BuildCardMeta(CardTypeHandoffSummary, validatedCard, map[string]any{
		"yx_sender_role": RoleAIBot,
	})
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, err.Error(), nil)
	}
	// A private handoff already produced its AI summary. Record the group
	// transition separately, keeping the original summary in the timeline.
	messageType := "outgoing"
	if targetMode == SessionModeEscrow && extractSessionMode(conv.Meta, false, false) == SessionModeHuman {
		messageType = "activity"
		fallbackText = "已从一对一售前转入群，卖家和客服可参与会话。"
		cardMeta = json.RawMessage(`{"yx_sender_role":"system"}`)
	}
	cardMsg, err := s.store.InsertMessage(ctx, conv.ID, messageType, "sent", "text", fallbackText, fallbackText, botID, "agent", false, cardMeta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	cardMsg.ConversationUUID = conv.UUID

	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s.hydrateParticipantOnline(participants)

	stage := StageLocked
	gameAlias := ""
	productCode := handoffCard.ProductCode
	orderNo := ""
	var priceCents int64
	var snapshot json.RawMessage
	if room != nil {
		stage = room.EscrowStage
		gameAlias = room.GameAlias
		productCode = firstNonEmpty(room.ProductCode, productCode)
		orderNo = room.OrderNo
		priceCents = room.PriceCents
		snapshot = room.Snapshot
	} else if prodCtx != nil {
		gameAlias = prodCtx.GameAlias
		priceCents = prodCtx.PriceCents
	}
	copilot := BuildCopilotPack(stage, gameAlias, productCode, orderNo, priceCents, snapshot)

	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowHandoff, map[string]any{
		"mode":           targetMode,
		"assigned_agent": agent,
		"handoff_card":   handoffCard,
		"message":        cardMsg,
		"room":           room,
		"participants":   participants,
	})

	return &HandoffToEscrowResult{
		ConversationUUID: conv.UUID,
		Mode:             targetMode,
		AssignedAgent:    agent,
		HandoffCard:      handoffCard,
		CardMessage:      &cardMsg,
		Room:             room,
		Participants:     participants,
		Copilot:          copilot,
	}, nil
}

// AdvanceEscrowStage validates and performs a 5-step escrow stage transition,
// writes a system audit message, automatically pushes yx_eval_card upon reaching
// StagePayout (5), and fans out via WS.
func (s *Service) AdvanceEscrowStage(ctx context.Context, convUUID string, in AdvanceStageInput) (*AdvanceStageResult, error) {
	if !IsValidStage(in.Stage) {
		return nil, envelope.NewError(envelope.InputError, fmt.Sprintf("invalid escrow stage: %d", in.Stage), nil)
	}
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	if room == nil {
		return nil, envelope.NewError(envelope.NotFoundError, "escrow room not found for conversation", nil)
	}
	if !CanTransitionStage(room.EscrowStage, in.Stage) {
		return nil, envelope.NewError(
			envelope.InputError,
			fmt.Sprintf("invalid stage transition from %d(%s) to %d(%s)",
				room.EscrowStage, StageLabel(room.EscrowStage), in.Stage, StageLabel(in.Stage)),
			nil,
		)
	}

	prevStage := room.EscrowStage
	var contractPtr *string
	if trimmed := strings.TrimSpace(in.ContractNo); trimmed != "" {
		contractPtr = &trimmed
	}
	updatedRoom, err := s.store.UpdateEscrowStage(ctx, conv.ID, in.Stage, contractPtr)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	updatedRoom.ConversationUUID = conv.UUID

	actorID := in.ActorID
	if actorID <= 0 {
		if conv.AssignedUserID != nil && *conv.AssignedUserID > 0 {
			actorID = *conv.AssignedUserID
		} else if sysID, err := s.store.GetAIBotOrSystemUserID(ctx); err == nil {
			actorID = sysID
		}
	}

	auditText := fmt.Sprintf("担保进度已更新：%s → %s", StageLabel(prevStage), StageLabel(in.Stage))
	if note := strings.TrimSpace(in.Note); note != "" {
		auditText += fmt.Sprintf("（备注：%s）", note)
	}
	auditMeta, _ := json.Marshal(map[string]any{
		"yx_event":       "stage_changed",
		"yx_sender_role": RoleAgent,
		"from_stage":     prevStage,
		"to_stage":       in.Stage,
		"stage_label":    StageLabel(in.Stage),
		"note":           strings.TrimSpace(in.Note),
	})
	auditMsg, err := s.store.InsertMessage(ctx, conv.ID, "activity", "sent", "text", auditText, auditText, actorID, "agent", false, auditMeta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	auditMsg.ConversationUUID = conv.UUID

	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s.hydrateParticipantOnline(participants)

	var evalCardMsg *RoomMessage
	if in.Stage == StagePayout {
		agentName := "游选交易专员"
		staffCode := "YX-OFFICIAL"
		agentID := actorID
		if conv.AssignedUserID != nil && *conv.AssignedUserID > 0 {
			agentID = *conv.AssignedUserID
		}
		if agentID > 0 {
			if u, err := s.store.GetUserByID(ctx, agentID); err == nil {
				agentName = u.DisplayName()
			}
			if st, err := s.store.FindStaffByUserID(ctx, agentID); err == nil && st != nil {
				staffCode = st.StaffCode
				if st.DisplayName != "" {
					agentName = st.DisplayName
				}
			}
		}

		evalPayload, _ := json.Marshal(EvalCard{
			OrderNo:   updatedRoom.OrderNo,
			AgentName: agentName,
			StaffCode: staffCode,
			Submitted: false,
			Score:     0,
			Comment:   "",
		})
		validated, fallbackText, err := ValidateCard(CardTypeEval, evalPayload)
		if err == nil {
			cardMeta, _ := BuildCardMeta(CardTypeEval, validated, map[string]any{
				"yx_sender_role": RoleAgent,
				"yx_auto_eval":   true,
			})
			if msg, err := s.store.InsertMessage(ctx, conv.ID, "outgoing", "sent", "text", fallbackText, fallbackText, actorID, "agent", false, cardMeta); err == nil {
				msg.ConversationUUID = conv.UUID
				evalCardMsg = &msg
			}
		}
	}

	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowStageUpdate, map[string]any{
		"room":              updatedRoom,
		"previous_stage":    prevStage,
		"stage":             in.Stage,
		"stage_label":       StageLabel(in.Stage),
		"audit_message":     auditMsg,
		"eval_card_message": evalCardMsg,
	})
	if evalCardMsg != nil {
		s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowCard, map[string]any{
			"card_type": CardTypeEval,
			"message":   evalCardMsg,
		})
	}

	return &AdvanceStageResult{
		Room:          &updatedRoom,
		AuditMessage:  &auditMsg,
		EvalCardMsg:   evalCardMsg,
		PreviousStage: prevStage,
		CurrentStage:  in.Stage,
		StageLabel:    StageLabel(in.Stage),
	}, nil
}

// SendStructuredCard validates one of the 5 allowed yx_* structured cards,
// persists it into conversation_messages.meta, and broadcasts it to all room participants.
func (s *Service) SendStructuredCard(ctx context.Context, convUUID string, in SendCardInput) (*RoomMessage, error) {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	validated, fallbackText, err := ValidateCard(in.CardType, in.Payload)
	if err != nil {
		return nil, envelope.NewError(envelope.InputError, err.Error(), nil)
	}

	senderID := in.SenderID
	if senderID <= 0 {
		if conv.AssignedUserID != nil && *conv.AssignedUserID > 0 {
			senderID = *conv.AssignedUserID
		} else if sysID, err := s.store.GetAIBotOrSystemUserID(ctx); err == nil {
			senderID = sysID
		}
	}
	senderRole := in.SenderRole
	if !IsValidParticipantRole(senderRole) {
		senderRole = RoleAgent
	}

	meta, err := BuildCardMeta(in.CardType, validated, map[string]any{
		"yx_sender_role": senderRole,
	})
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, err.Error(), nil)
	}

	msg, err := s.store.InsertMessage(ctx, conv.ID, "outgoing", "sent", "text", fallbackText, fallbackText, senderID, "agent", false, meta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	msg.ConversationUUID = conv.UUID

	// Sync contract_no onto escrow_rooms when pushing a contract card.
	if in.CardType == CardTypeContract {
		if cc, ok := validated.(ContractCard); ok && cc.ContractNo != "" {
			if room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID); err == nil && room != nil {
				cn := cc.ContractNo
				_, _ = s.store.UpdateEscrowStage(ctx, conv.ID, room.EscrowStage, &cn)
			}
		}
	}

	participants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowCard, map[string]any{
		"card_type": in.CardType,
		"message":   msg,
	})
	return &msg, nil
}

// AddParticipant adds a buyer/seller/agent/supervisor/ai_bot to the conversation room.
func (s *Service) AddParticipant(ctx context.Context, convUUID string, in AddParticipantInput) (*Participant, error) {
	if !IsValidParticipantRole(in.Role) {
		return nil, envelope.NewError(envelope.InputError, fmt.Sprintf("invalid participant role %q", in.Role), nil)
	}
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	var userID int
	if in.UserID > 0 {
		u, err := s.store.GetUserByID(ctx, in.UserID)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		userID = u.ID
	} else {
		u, err := s.store.FindOrCreateContactUser(ctx, in.ExternalUserID, in.Name, in.Email)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		userID = u.ID
	}

	p, err := s.store.UpsertParticipant(ctx, conv.ID, userID, in.Role)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	participants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.hydrateParticipantOnline(participants)
	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowParticipant, map[string]any{
		"action":       "joined",
		"participant":  p,
		"participants": participants,
	})
	return &p, nil
}

// MuteParticipant toggles is_muted on an active participant and notifies the room.
func (s *Service) MuteParticipant(ctx context.Context, convUUID string, userID int, muted bool) (*Participant, error) {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	if err := s.store.SetParticipantMuted(ctx, conv.ID, userID, muted); err != nil {
		return nil, wrapStoreErr(err)
	}
	p, err := s.store.GetActiveParticipant(ctx, conv.ID, userID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	participants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.hydrateParticipantOnline(participants)
	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowParticipant, map[string]any{
		"action":       "muted",
		"user_id":      userID,
		"is_muted":     muted,
		"participant":  p,
		"participants": participants,
	})
	return p, nil
}

// RemoveParticipant marks left_at = NOW() on the participant and notifies the room.
func (s *Service) RemoveParticipant(ctx context.Context, convUUID string, userID int) error {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return wrapStoreErr(err)
	}
	beforeParticipants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	if err := s.store.RemoveParticipant(ctx, conv.ID, userID); err != nil {
		return wrapStoreErr(err)
	}
	afterParticipants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.hydrateParticipantOnline(afterParticipants)

	// Fan out to both remaining participants and the removed user so their UI updates immediately.
	s.broadcastRoomEvent(conv.UUID, beforeParticipants, wsmodels.MessageTypeEscrowParticipant, map[string]any{
		"action":       "removed",
		"user_id":      userID,
		"participants": afterParticipants,
	})
	return nil
}

// TransferEscrowRoom reassigns the room to another agent, adds the new agent as
// participant, records an audit message, and broadcasts the change.
func (s *Service) TransferEscrowRoom(ctx context.Context, convUUID string, in TransferRoomInput) (*EscrowRoomDetail, error) {
	targetID := in.TargetAgentID
	if targetID <= 0 {
		targetID = in.AgentID
	}
	if targetID <= 0 {
		return nil, envelope.NewError(envelope.InputError, "target_agent_id is required", nil)
	}

	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	targetAgent, err := s.store.GetUserByID(ctx, targetID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	fromAgentID := in.FromAgentID
	inheritedRole := RoleAgent
	fromAgentName := ""
	shouldReassignPrimary := true

	if fromAgentID > 0 && fromAgentID != targetAgent.ID {
		if existing, pErr := s.store.GetActiveParticipant(ctx, conv.ID, fromAgentID); pErr == nil && existing != nil {
			if existing.Role == RoleAgent || existing.Role == RoleSupervisor {
				inheritedRole = existing.Role
			}
			fromAgentName = strings.TrimSpace(existing.DisplayName)
		}
		if fromAgentName == "" {
			if fromUser, uErr := s.store.GetUserByID(ctx, fromAgentID); uErr == nil {
				fromAgentName = fromUser.DisplayName()
			}
		}
		// Only reassign primary conversation assignee when replacing the primary assignee (or unassigned).
		if conv.AssignedUserID != nil && *conv.AssignedUserID != fromAgentID {
			shouldReassignPrimary = false
		}
	}

	if shouldReassignPrimary {
		if err := s.store.AssignConversationAgent(ctx, conv.ID, targetAgent.ID); err != nil {
			return nil, wrapStoreErr(err)
		}
	}
	if _, err := s.store.UpsertParticipant(ctx, conv.ID, targetAgent.ID, inheritedRole); err != nil {
		return nil, wrapStoreErr(err)
	}
	if fromAgentID > 0 && fromAgentID != targetAgent.ID {
		if err := s.store.RemoveParticipant(ctx, conv.ID, fromAgentID); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	actorID := in.ActorID
	if actorID <= 0 {
		actorID = targetAgent.ID
	}
	transferText := fmt.Sprintf("担保专员已转接至 %s", targetAgent.DisplayName())
	if fromAgentName != "" {
		transferText = fmt.Sprintf("客服 %s 已转接给 %s（历史聊天记录已同步可见）", fromAgentName, targetAgent.DisplayName())
	}
	if note := strings.TrimSpace(in.Note); note != "" {
		transferText += fmt.Sprintf("（备注：%s）", note)
	}
	auditMeta, _ := json.Marshal(map[string]any{
		"yx_event":        "room_transferred",
		"yx_sender_role":  RoleAgent,
		"from_agent_id":   fromAgentID,
		"target_agent_id": targetAgent.ID,
	})
	auditMsg, _ := s.store.InsertMessage(ctx, conv.ID, "activity", "sent", "text", transferText, transferText, actorID, "agent", false, auditMeta)

	detail, err := s.GetEscrowRoomDetail(ctx, convUUID)
	if err != nil {
		return nil, err
	}
	if auditMsg.ID > 0 {
		auditMsg.ConversationUUID = conv.UUID
		s.broadcastRoomEvent(conv.UUID, detail.Participants, wsmodels.MessageTypeEscrowMessage, map[string]any{
			"message": auditMsg,
		})
	}
	s.broadcastRoomEvent(conv.UUID, detail.Participants, wsmodels.MessageTypeEscrowParticipant, map[string]any{
		"action":          "transferred",
		"from_agent_id":   fromAgentID,
		"target_agent_id": targetAgent.ID,
		"target_agent":    targetAgent.DisplayName(),
		"participants":    detail.Participants,
	})
	return detail, nil
}

// GenerateCopilotPack returns stage-aware 验号清单 and 3-4 quick-reply drafts for the agent.
func (s *Service) GenerateCopilotPack(ctx context.Context, convUUID string) (*CopilotPack, error) {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	stage := StageLocked
	gameAlias := ""
	productCode := ""
	orderNo := ""
	var priceCents int64
	var snapshot json.RawMessage
	if room != nil {
		stage = room.EscrowStage
		gameAlias = room.GameAlias
		productCode = room.ProductCode
		orderNo = room.OrderNo
		priceCents = room.PriceCents
		snapshot = room.Snapshot
	} else if prod := extractProductContext(conv.Meta); prod != nil {
		gameAlias = prod.GameAlias
		productCode = prod.ProductCode
		priceCents = prod.PriceCents
	}

	pack := BuildCopilotPack(stage, gameAlias, productCode, orderNo, priceCents, snapshot)
	return &pack, nil
}

// ListTimeoutAlerts returns escrow rooms stuck in active stages (1..4) longer than thresholdMinutes.
func (s *Service) ListTimeoutAlerts(ctx context.Context, thresholdMinutes int) ([]EscrowAlert, error) {
	if thresholdMinutes <= 0 {
		thresholdMinutes = 30
	}
	alerts, err := s.store.ListTimeoutAlerts(ctx, thresholdMinutes)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	return alerts, nil
}

// VerifyStaffIdentity performs public anti-fraud verification against cs_staff_identities.
func (s *Service) VerifyStaffIdentity(ctx context.Context, code, qq, wx string) (*StaffVerifyResult, error) {
	code = strings.TrimSpace(code)
	qq = strings.TrimSpace(qq)
	wx = strings.TrimSpace(wx)
	if code == "" && qq == "" && wx == "" {
		return nil, envelope.NewError(envelope.InputError, "at least one of code, qq, or wx query parameter is required", nil)
	}

	st, err := s.store.FindStaffIdentity(ctx, code, qq, wx)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	if st == nil {
		return &StaffVerifyResult{
			Verified:   false,
			IsActive:   false,
			WarningTip: "未查询到官方客服信息，高度疑似假冒客服，请立即停止沟通并勿向陌生账户转账！",
		}, nil
	}

	res := &StaffVerifyResult{
		Verified:    st.IsActive,
		StaffCode:   st.StaffCode,
		DisplayName: st.DisplayName,
		IsActive:    st.IsActive,
	}
	if st.QQNumber != nil {
		res.QQNumber = *st.QQNumber
	}
	if st.WXID != nil {
		res.WXID = *st.WXID
	}
	if st.IsActive {
		res.WarningTip = "已核验为游选官方认证客服，请全程在平台群内交易，切勿私下扫码或转账。"
	} else {
		res.WarningTip = "该工号已停用或离职，请勿继续交易或转账，谨防冒充诈骗！"
	}
	return res, nil
}

// ListStaffIdentities lists all official CS staff records.
func (s *Service) ListStaffIdentities(ctx context.Context) ([]StaffIdentity, error) {
	rows, err := s.store.ListStaffIdentities(ctx)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	return rows, nil
}

// UpsertStaffIdentity creates or updates an official CS staff identity record.
func (s *Service) UpsertStaffIdentity(ctx context.Context, in UpsertStaffInput) (*StaffIdentity, error) {
	in.StaffCode = strings.TrimSpace(in.StaffCode)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.UserID <= 0 {
		return nil, envelope.NewError(envelope.InputError, "user_id is required", nil)
	}
	if in.StaffCode == "" {
		return nil, envelope.NewError(envelope.InputError, "staff_code is required", nil)
	}
	if in.DisplayName == "" {
		return nil, envelope.NewError(envelope.InputError, "display_name is required", nil)
	}
	st, err := s.store.UpsertStaffIdentity(ctx, in)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	return &st, nil
}

// EnsurePublicSupportSession creates or resumes a unified AI+Human support session
// for youxi-web-v3, injects context_link product metadata, and produces an
// immediate L1 AI assistant reply tagged with meta.yx_sender_role = "ai_bot".
func (s *Service) EnsurePublicSupportSession(ctx context.Context, in PublicSessionInput) (*PublicSessionState, error) {
	var conv ConversationRecord
	var createdNew bool

	if uuid := strings.TrimSpace(in.ConversationUUID); uuid != "" {
		existing, err := s.store.GetConversationByUUID(ctx, uuid)
		if err == nil {
			conv = existing
		} else if !errors.Is(err, ErrNotFound) {
			return nil, wrapStoreErr(err)
		}
	}

	if conv.ID == 0 {
		createdNew = true
		buyer, err := s.store.FindOrCreateContactUser(ctx, in.BuyerExternalID, firstNonEmpty(in.BuyerName, "游选访客"), in.BuyerEmail)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		inboxID, err := s.store.EnsureDefaultEscrowInbox(ctx)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		statusID, err := s.store.GetStatusIDByName(ctx, "Open")
		if err != nil {
			return nil, wrapStoreErr(err)
		}

		subject := "游选智能客服咨询"
		if in.ContextLink != nil && in.ContextLink.Title != "" {
			subject = fmt.Sprintf("咨询：%s", truncateText(in.ContextLink.Title, 60))
		}
		metaBytes, _ := json.Marshal(map[string]any{
			"yx_mode":         SessionModeAI,
			"yx_context_link": in.ContextLink,
		})
		conv, err = s.store.CreateConversation(ctx, buyer.ID, inboxID, statusID, nil, subject, metaBytes)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		_, _ = s.store.UpsertParticipant(ctx, conv.ID, buyer.ID, RoleBuyer)
		if botID, err := s.store.GetAIBotOrSystemUserID(ctx); err == nil && botID > 0 {
			_, _ = s.store.UpsertParticipant(ctx, conv.ID, botID, RoleAIBot)
		}

		// Attach a structured yx_product_card when context_link carries a product.
		if in.ContextLink != nil && (in.ContextLink.ProductCode != "" || in.ContextLink.ProductID > 0) && in.ContextLink.Title != "" {
			rawProdCard, _ := json.Marshal(ProductCard{
				ProductID:   in.ContextLink.ProductID,
				ProductCode: firstNonEmpty(in.ContextLink.ProductCode, fmt.Sprintf("P-%d", in.ContextLink.ProductID)),
				Title:       in.ContextLink.Title,
				GameAlias:   in.ContextLink.GameAlias,
				PriceCents:  in.ContextLink.PriceCents,
				ServerLabel: in.ContextLink.ServerLabel,
				Highlights:  in.ContextLink.Highlights,
				URL:         in.ContextLink.URL,
				ValuePct:    in.ContextLink.ValuePct,
			})
			if validated, fallbackText, err := ValidateCard(CardTypeProduct, rawProdCard); err == nil {
				cardMeta, _ := BuildCardMeta(CardTypeProduct, validated, map[string]any{
					"yx_sender_role": RoleBuyer,
				})
				_, _ = s.store.InsertMessage(ctx, conv.ID, "incoming", "received", "text", fallbackText, fallbackText, buyer.ID, "contact", false, cardMeta)
			}
		}
	} else if in.ContextLink != nil {
		// Refresh product context_link on resumed session.
		updated := mergeConvMeta(conv.Meta, map[string]any{
			"yx_context_link": in.ContextLink,
		})
		_ = s.store.UpdateConversationMeta(ctx, conv.ID, updated)
		conv.Meta = updated
	}

	prodCtx := in.ContextLink
	if prodCtx == nil {
		prodCtx = extractProductContext(conv.Meta)
	}

	var aiReply *RoomMessage
	initialQ := strings.TrimSpace(in.InitialQuestion)
	if initialQ != "" {
		userMeta, _ := json.Marshal(map[string]any{"yx_sender_role": RoleBuyer})
		_, err := s.store.InsertMessage(ctx, conv.ID, "incoming", "received", "text", initialQ, initialQ, conv.ContactID, "contact", false, userMeta)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	room, _ := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	mode := extractSessionMode(conv.Meta, room != nil, conv.AssignedUserID != nil)

	if mode == SessionModeAI && (createdNew || initialQ != "") {
		replyMsg, err := s.generateAndStoreAIReply(ctx, conv, prodCtx, initialQ)
		if err == nil {
			aiReply = &replyMsg
		}
	}

	state, err := s.GetPublicSupportSession(ctx, conv.UUID)
	if err != nil {
		return nil, err
	}
	state.AIReply = aiReply
	return state, nil
}

// GetPublicSupportSession returns the unified session state, messages, participants, and escrow room.
func (s *Service) GetPublicSupportSession(ctx context.Context, convUUID string) (*PublicSessionState, error) {
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s.hydrateParticipantOnline(participants)

	messages, err := s.store.ListRecentMessages(ctx, conv.ID, 100)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	mode := extractSessionMode(conv.Meta, room != nil, conv.AssignedUserID != nil)

	return &PublicSessionState{
		ConversationUUID: conv.UUID,
		ConversationID:   conv.ID,
		Mode:             mode,
		BuyerUserID:      conv.ContactID,
		ContextLink:      extractProductContext(conv.Meta),
		Room:             room,
		Participants:     participants,
		Messages:         messages,
		Evaluation:       extractEvaluation(conv.Meta),
	}, nil
}

// SendPublicSessionMessage posts a buyer/visitor message in a unified session.
// If in AI mode, produces an instant L1 AI reply; if in Human/Escrow mode, fans
// out in real time to the assigned agent and all active room participants.
func (s *Service) SendPublicSessionMessage(ctx context.Context, convUUID string, in PublicSessionMessageInput) (*PublicSessionMessageResult, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return nil, envelope.NewError(envelope.InputError, "content is required", nil)
	}
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	senderID := conv.ContactID
	// This endpoint is buyer-only. Sender identity comes from the session.
	senderRole := RoleBuyer

	if p, err := s.store.GetActiveParticipant(ctx, conv.ID, senderID); err == nil && p != nil && p.IsMuted {
		return nil, envelope.NewError(envelope.PermissionError, "您已被当前群禁言，暂无法发送消息", nil)
	}

	msgMeta, _ := json.Marshal(map[string]any{
		"yx_sender_role": senderRole,
	})
	userMsg, err := s.store.InsertMessage(ctx, conv.ID, "incoming", "received", "text", content, content, senderID, "contact", false, msgMeta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	userMsg.ConversationUUID = conv.UUID

	participants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowMessage, map[string]any{
		"message": userMsg,
	})

	room, _ := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	mode := extractSessionMode(conv.Meta, room != nil, conv.AssignedUserID != nil)

	res := &PublicSessionMessageResult{
		Mode:    mode,
		Message: &userMsg,
	}
	if mode == SessionModeAI {
		replyMsg, err := s.generateAndStoreAIReply(ctx, conv, extractProductContext(conv.Meta), content)
		if err == nil {
			res.AIReply = &replyMsg
			s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowMessage, map[string]any{
				"message": replyMsg,
			})
		}
	}
	return res, nil
}

// SendOpenParticipantMessage posts a message on behalf of a verified escrow
// participant (such as the seller or buyer) through the authenticated OpenAPI
// / JWT bridge, preserving true sender_id and yx_sender_role attribution.
func (s *Service) SendOpenParticipantMessage(ctx context.Context, convUUID string, in OpenParticipantMessageInput) (*PublicSessionMessageResult, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return nil, envelope.NewError(envelope.InputError, "content is required", nil)
	}
	role := strings.TrimSpace(strings.ToLower(in.SenderRole))
	if role != RoleSeller && role != RoleBuyer {
		return nil, envelope.NewError(envelope.InputError, "sender_role must be seller or buyer", nil)
	}
	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	participants, err := s.store.ListActiveParticipants(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	var matched *Participant
	for i := range participants {
		p := &participants[i]
		if in.SenderUserID > 0 && p.UserID == in.SenderUserID {
			matched = p
			break
		}
		if p.Role == role {
			matched = p
			break
		}
	}
	if matched == nil {
		return nil, envelope.NewError(envelope.NotFoundError, "participant not found in escrow room", nil)
	}
	if matched.IsMuted {
		return nil, envelope.NewError(envelope.PermissionError, "您已被当前群禁言，暂无法发送消息", nil)
	}

	msgMeta, _ := json.Marshal(map[string]any{
		"yx_sender_role": matched.Role,
	})
	msg, err := s.store.InsertMessage(ctx, conv.ID, "incoming", "received", "text", content, content, matched.UserID, "contact", false, msgMeta)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	msg.ConversationUUID = conv.UUID

	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowMessage, map[string]any{
		"message": msg,
	})

	room, _ := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	mode := extractSessionMode(conv.Meta, room != nil, conv.AssignedUserID != nil)
	return &PublicSessionMessageResult{
		Mode:    mode,
		Message: &msg,
	}, nil
}

// SubmitPublicEvaluation persists a buyer satisfaction rating (1-5 stars + optional comment)
// to PostgreSQL across conversations.meta, conversation_messages (updating any existing
// yx_eval_card or inserting a submitted one), and escrow_rooms.snapshot, then fans out via WS.
func (s *Service) SubmitPublicEvaluation(ctx context.Context, convUUID string, in PublicEvaluateInput) (*PublicEvaluateResult, error) {
	score := in.Score
	if score == 0 && in.Rating != 0 {
		score = in.Rating
	}
	if score < 1 || score > 5 {
		return nil, envelope.NewError(envelope.InputError, "score must be between 1 and 5", nil)
	}
	comment := strings.TrimSpace(firstNonEmpty(in.Comment, in.Feedback))
	if len([]rune(comment)) > 500 {
		comment = string([]rune(comment)[:500])
	}

	conv, err := s.store.GetConversationByUUID(ctx, convUUID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	room, err := s.store.GetEscrowRoomByConvID(ctx, conv.ID)
	if err != nil {
		return nil, wrapStoreErr(err)
	}

	orderNo := strings.TrimSpace(in.OrderNo)
	if orderNo == "" && room != nil {
		orderNo = room.OrderNo
	}
	if orderNo == "" {
		short := conv.UUID
		if len(short) > 8 {
			short = short[:8]
		}
		orderNo = fmt.Sprintf("YX-CS-%s", strings.ToUpper(short))
	}

	agentName := strings.TrimSpace(in.AgentName)
	staffCode := strings.TrimSpace(in.StaffCode)
	if conv.AssignedUserID != nil && *conv.AssignedUserID > 0 {
		if agentName == "" {
			if u, err := s.store.GetUserByID(ctx, *conv.AssignedUserID); err == nil {
				agentName = u.DisplayName()
			}
		}
		if staffCode == "" || agentName == "" {
			if st, err := s.store.FindStaffByUserID(ctx, *conv.AssignedUserID); err == nil && st != nil {
				if staffCode == "" {
					staffCode = st.StaffCode
				}
				if agentName == "" {
					agentName = st.DisplayName
				}
			}
		}
	}
	if agentName == "" {
		agentName = "游选官方专员"
	}
	if staffCode == "" {
		staffCode = "YX-OFFICIAL"
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	evalRec := EvalRecord{
		OrderNo:     orderNo,
		AgentName:   agentName,
		StaffCode:   staffCode,
		Score:       score,
		Comment:     comment,
		Submitted:   true,
		SubmittedAt: nowStr,
	}

	// 1. Persist structured evaluation in conversations.meta.
	updatedConvMeta := mergeConvMeta(conv.Meta, map[string]any{
		"yx_evaluation": evalRec,
	})
	if err := s.store.UpdateConversationMeta(ctx, conv.ID, updatedConvMeta); err != nil {
		return nil, wrapStoreErr(err)
	}

	// 2. Sync onto escrow_rooms.snapshot when an escrow room exists.
	if room != nil {
		updatedSnap := mergeConvMeta(room.Snapshot, map[string]any{
			"evaluation": evalRec,
		})
		if err := s.store.UpdateEscrowSnapshot(ctx, conv.ID, updatedSnap); err != nil {
			return nil, wrapStoreErr(err)
		}
	}

	// 3. Update latest yx_eval_card message in place, or insert a submitted yx_eval_card message.
	evalCard := EvalCard{
		OrderNo:   orderNo,
		AgentName: agentName,
		StaffCode: staffCode,
		Submitted: true,
		Score:     score,
		Comment:   comment,
	}
	rawCard, _ := json.Marshal(evalCard)
	validated, fallbackText, err := ValidateCard(CardTypeEval, rawCard)
	if err != nil {
		return nil, envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	cardMeta, err := BuildCardMeta(CardTypeEval, validated, map[string]any{
		"yx_sender_role":  RoleBuyer,
		"yx_evaluated_at": nowStr,
	})
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, err.Error(), nil)
	}

	var cardMsg *RoomMessage
	recentMsgs, _ := s.store.ListRecentMessages(ctx, conv.ID, 100)
	for i := len(recentMsgs) - 1; i >= 0; i-- {
		var m map[string]any
		if len(recentMsgs[i].Meta) > 0 && json.Unmarshal(recentMsgs[i].Meta, &m) == nil {
			if m["yx_card_type"] == CardTypeEval {
				if err := s.store.UpdateMessageMeta(ctx, recentMsgs[i].ID, cardMeta); err == nil {
					updated := recentMsgs[i]
					updated.Meta = cardMeta
					updated.ConversationUUID = conv.UUID
					cardMsg = &updated
				}
				break
			}
		}
	}

	if cardMsg == nil {
		inserted, err := s.store.InsertMessage(ctx, conv.ID, "incoming", "received", "text", fallbackText, fallbackText, conv.ContactID, "contact", false, cardMeta)
		if err != nil {
			return nil, wrapStoreErr(err)
		}
		inserted.ConversationUUID = conv.UUID
		cardMsg = &inserted
	}

	participants, _ := s.store.ListActiveParticipants(ctx, conv.ID)
	s.broadcastRoomEvent(conv.UUID, participants, wsmodels.MessageTypeEscrowCard, map[string]any{
		"card_type":  CardTypeEval,
		"message":    cardMsg,
		"evaluation": evalRec,
	})

	return &PublicEvaluateResult{
		ConversationUUID: conv.UUID,
		Evaluation:       evalRec,
		CardMessage:      cardMsg,
	}, nil
}

// --- AI Synthesis, Copilot & Helpers ---

// SynthesizeHandoffSummary builds a structured HandoffSummaryCard from recent
// conversation messages. It attempts LLM completion if configured and cleanly
// falls back to a deterministic Chinese escrow summarizer when no LLM is available.
func (s *Service) SynthesizeHandoffSummary(ctx context.Context, msgs []RoomMessage, prodCtx *ProductContext, reason string) HandoffSummaryCard {
	fallback := buildDeterministicHandoffSummary(msgs, prodCtx, reason)
	if s.ai == nil {
		return fallback
	}

	var transcript strings.Builder
	for _, m := range msgs {
		text := strings.TrimSpace(m.TextContent)
		if text == "" {
			text = strings.TrimSpace(m.Content)
		}
		if text == "" {
			continue
		}
		transcript.WriteString(fmt.Sprintf("[%s] %s\n", firstNonEmpty(m.SenderRole, m.SenderType), text))
	}

	sysPrompt := `你是游选游戏账号担保交易平台的 AI 交接助手。请将前置对话压缩为严格 JSON 对象，字段如下：
{"summary":"一句话核心总结","buyer_intent":"买家核心诉求","product_code":"商品编号","key_questions":["关键问题"],"risk_flags":["风控提示"],"recommended_actions":["建议动作"]}
仅输出 JSON，不要包含 Markdown 代码块。`
	userPrompt := fmt.Sprintf("转接原因：%s\n商品上下文：%s\n历史对话：\n%s",
		reason, mustCompactJSON(prodCtx), transcript.String())

	aiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	raw, err := s.ai.CompletionRaw(aiCtx, sysPrompt, userPrompt)
	if err != nil {
		return fallback
	}
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(raw), "```"), "```json"))
	var parsed HandoffSummaryCard
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || strings.TrimSpace(parsed.Summary) == "" {
		return fallback
	}
	if parsed.ProductCode == "" {
		parsed.ProductCode = fallback.ProductCode
	}
	if parsed.BuyerIntent == "" {
		parsed.BuyerIntent = fallback.BuyerIntent
	}
	if len(parsed.KeyQuestions) == 0 {
		parsed.KeyQuestions = fallback.KeyQuestions
	}
	if len(parsed.RiskFlags) == 0 {
		parsed.RiskFlags = fallback.RiskFlags
	}
	if len(parsed.RecommendedActions) == 0 {
		parsed.RecommendedActions = fallback.RecommendedActions
	}
	return parsed
}

func buildDeterministicHandoffSummary(msgs []RoomMessage, prodCtx *ProductContext, reason string) HandoffSummaryCard {
	var buyerTexts []string
	var keyQuestions []string
	riskSet := make(map[string]struct{})
	var riskFlags []string

	addRisk := func(flag string) {
		if _, exists := riskSet[flag]; !exists {
			riskSet[flag] = struct{}{}
			riskFlags = append(riskFlags, flag)
		}
	}

	questionSignals := []string{"?", "？", "吗", "怎么", "多少", "包赔", "验号", "换绑", "砍价", "便宜", "实名", "二次", "皮肤", "段位"}
	riskKeywords := map[string]string{
		"私下": "买家提及私下交易，需提醒严格走平台群",
		"微信": "对话出现站外微信引流词，请注意防诈提醒",
		"qq": "对话出现站外 QQ 联系方式，请注意核验防诈",
		"闲鱼": "对话提及第三方平台交易，存在脱媒风险",
		"转账": "涉及转账词，请提醒切勿向个人账户打款",
		"扫码": "涉及扫码词，需防范虚假收款码诈骗",
		"找回": "买家高度关注找回风险，建议重点介绍永久包赔与电子合同",
		"封号": "买家关注封号/违规记录，验号环节需核查信誉分与处罚记录",
	}

	for _, m := range msgs {
		role := m.SenderRole
		if role == "" {
			if m.SenderType == "contact" {
				role = RoleBuyer
			} else {
				role = RoleAgent
			}
		}
		text := strings.TrimSpace(m.TextContent)
		if text == "" {
			text = strings.TrimSpace(m.Content)
		}
		if text == "" || strings.HasPrefix(text, "[") {
			continue
		}
		lower := strings.ToLower(text)
		for kw, tip := range riskKeywords {
			if strings.Contains(lower, kw) {
				addRisk(tip)
			}
		}
		if role == RoleBuyer {
			buyerTexts = append(buyerTexts, text)
			for _, sig := range questionSignals {
				if strings.Contains(text, sig) {
					if len(keyQuestions) < 5 {
						keyQuestions = append(keyQuestions, truncateText(text, 80))
					}
					break
				}
			}
		}
	}

	productCode := ""
	productTitle := ""
	var priceCents int64
	if prodCtx != nil {
		productCode = prodCtx.ProductCode
		productTitle = prodCtx.Title
		priceCents = prodCtx.PriceCents
	}
	if priceCents >= 100000 {
		addRisk(fmt.Sprintf("高客单价商品（¥%.2f），建议强制签署法大大电子包赔合同并录屏验号", float64(priceCents)/100.0))
	}

	buyerIntent := "售前咨询并申请人工担保专员介入"
	joinedBuyer := strings.Join(buyerTexts, " ")
	switch {
	case strings.Contains(joinedBuyer, "下单") || strings.Contains(joinedBuyer, "买了") || strings.Contains(joinedBuyer, "锁号") || strings.Contains(reason, "下单"):
		buyerIntent = "高意向拍下锁号，准备进入群聊验号交接"
	case strings.Contains(joinedBuyer, "砍价") || strings.Contains(joinedBuyer, "便宜") || strings.Contains(joinedBuyer, "最低"):
		buyerIntent = "意向议价，需协助联系卖家确认底价"
	case strings.Contains(joinedBuyer, "包赔") || strings.Contains(joinedBuyer, "找回") || strings.Contains(joinedBuyer, "安全"):
		buyerIntent = "关注账号安全与找回包赔保障条款"
	case strings.Contains(joinedBuyer, "验号") || strings.Contains(joinedBuyer, "截图"):
		buyerIntent = "申请人工上号核验账号资产与绑定状态"
	}

	summaryParts := []string{}
	if productCode != "" || productTitle != "" {
		summaryParts = append(summaryParts, fmt.Sprintf("咨询商品 %s %s", productCode, truncateText(productTitle, 32)))
	}
	if len(buyerTexts) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("前置共 %d 条买家发言，最近关注：%s", len(buyerTexts), truncateText(buyerTexts[len(buyerTexts)-1], 60)))
	} else {
		summaryParts = append(summaryParts, "买家直接发起人工/担保转接")
	}
	if strings.TrimSpace(reason) != "" {
		summaryParts = append(summaryParts, fmt.Sprintf("转接触发：%s", strings.TrimSpace(reason)))
	}

	recommended := []string{
		"核对买家意向并展示官方工号核验入口",
		"确认账号锁号状态与包赔方案后推进验号清单",
	}
	if len(riskFlags) > 0 {
		recommended = append(recommended, "第一时间在群内发送防诈骗与站内担保安全提示")
	}
	if keyQuestions == nil {
		keyQuestions = []string{}
	}
	if riskFlags == nil {
		riskFlags = []string{}
	}

	return HandoffSummaryCard{
		Summary:            strings.Join(summaryParts, "；"),
		BuyerIntent:        buyerIntent,
		ProductCode:        productCode,
		KeyQuestions:       keyQuestions,
		RiskFlags:          riskFlags,
		RecommendedActions: recommended,
	}
}

// BuildCopilotPack constructs a deterministic stage-aware 验号清单 and 3-4 quick-reply
// drafts tailored to the game, escrow stage, and order snapshot.
func BuildCopilotPack(stage int, gameAlias, productCode, orderNo string, priceCents int64, snapshot json.RawMessage) CopilotPack {
	if !IsValidStage(stage) {
		stage = StageLocked
	}
	gameName := gameDisplayName(gameAlias)
	priceYuan := fmt.Sprintf("%.2f", float64(priceCents)/100.0)
	orderTag := firstNonEmpty(orderNo, "待生成订单")
	prodTag := firstNonEmpty(productCode, "当前咨询商品")

	checklist := []ChecklistItem{}
	switch stage {
	case StageLocked:
		checklist = append(checklist,
			ChecklistItem{ID: "lock_order", Title: "核对订单锁号与买家支付状态", Category: "锁号", Required: true, Hint: fmt.Sprintf("确认订单 %s（¥%s）资金已托管至平台", orderTag, priceYuan)},
			ChecklistItem{ID: "verify_parties", Title: "确认买卖双方均已进群且账号一致", Category: "锁号", Required: true, Hint: "提醒双方核验官方客服工号，严禁私下加好友交易"},
			ChecklistItem{ID: "seller_creds", Title: "私聊引导卖家提供上号验号凭证", Category: "锁号", Required: true, Hint: "准备进入阶段 2（验号）"},
		)
	case StageVerify:
		checklist = append(checklist,
			ChecklistItem{ID: "verify_login", Title: fmt.Sprintf("核验 %s 大区、角色名与等级", gameName), Category: "验号", Required: true, Hint: "对照商品详情快照逐项截屏存档"},
			ChecklistItem{ID: "verify_assets", Title: "核验核心高价值皮肤/道具/战力/段位", Category: "验号", Required: true, Hint: "如存在描述偏差，须在群内同步买家确认是否继续"},
			ChecklistItem{ID: "verify_ban", Title: "检查违规处罚记录、信誉分与防沉迷/二次实名状态", Category: "风控", Required: true, Hint: "重点确认无近期封号史、无异常借贷/人脸限制"},
		)
		switch strings.ToLower(strings.TrimSpace(gameAlias)) {
		case "wzry", "kog":
			checklist = append(checklist, ChecklistItem{ID: "wzry_skins", Title: "核对荣耀典藏/无双限定皮肤、铭文页与贵族等级", Category: "王者专项", Required: true, Hint: "核查营地绑定及微信/QQ区转移资格"})
		case "ys", "yuanshen", "genshin":
			checklist = append(checklist, ChecklistItem{ID: "ys_bind", Title: "核对米哈游通行证安全手机/邮箱与五星角色命座武器", Category: "原神专项", Required: true, Hint: "确认无死绑第三方（PSN/TapTap）或已明确披露"})
		case "sr", "bt", "hsr", "xqtd", "zzz", "jql":
			checklist = append(checklist, ChecklistItem{ID: "mihoyo_bind", Title: fmt.Sprintf("核对 %s 米哈游通行证换绑码、安全手机与核心星魂/音擎", gameName), Category: "米哈游专项", Required: true, Hint: "确认邮箱/第三方渠道死绑情况并告知买家"})
		case "mc", "mingchao", "ww":
			checklist = append(checklist, ChecklistItem{ID: "mc_bind", Title: "核对库洛通行证绑定手机/实名状态与五星共鸣者命座", Category: "鸣潮专项", Required: true, Hint: "核查官服/B服渠道及无异常封禁记录"})
		case "hpjy", "pubgm":
			checklist = append(checklist, ChecklistItem{ID: "hpjy_cars", Title: "核对载具皮肤、粉装/升级枪数量与安全锁状态", Category: "和平专项", Required: true, Hint: "确认无二级密码残留"})
		case "lol", "lolm", "cf", "cfm", "val", "valorant", "wmqy", "wwqy", "hyrz", "naruto", "sjz", "delta", "sjzxd":
			checklist = append(checklist, ChecklistItem{ID: "tencent_aq", Title: fmt.Sprintf("核查 %s 腾讯安全中心设备锁、密保手机与历史封禁", gameName), Category: "腾讯专项", Required: true, Hint: "确认可正常解绑安全手机并核验是否存在连体号风险"})
		case "yj", "yjwj", "naraka", "yjm":
			checklist = append(checklist, ChecklistItem{ID: "yj_bind", Title: "核对网易/Steam 平台绑定、红皮数量与历史违规记录", Category: "永劫专项", Required: true, Hint: "确认邮箱/手机换绑冷却期与账号归属地安全"})
		}
	case StageRebind:
		checklist = append(checklist,
			ChecklistItem{ID: "rebind_phone", Title: "协助解绑卖家原密保手机/邮箱并换绑买家信息", Category: "换绑", Required: true, Hint: "全程保留换绑成功截图"},
			ChecklistItem{ID: "rebind_pwd", Title: "买家修改登录密码并踢出所有历史登录设备", Category: "换绑", Required: true, Hint: "清除旧设备登录态与第三方授权"},
			ChecklistItem{ID: "rebind_confirm", Title: "买家重新登录确认可正常进入游戏", Category: "换绑", Required: true, Hint: "确认无异常顶号后进入电子合同签约"},
		)
	case StageContract:
		checklist = append(checklist,
			ChecklistItem{ID: "contract_push", Title: "在群内发送法大大电子合同", Category: "签约", Required: true, Hint: "核对订单号、交易金额与包赔期限"},
			ChecklistItem{ID: "contract_sign", Title: "核验买卖双方均已完成实名电子签章", Category: "签约", Required: true, Hint: "双方签章生效后方可进入放款阶段"},
		)
	case StagePayout:
		checklist = append(checklist,
			ChecklistItem{ID: "payout_done", Title: "确认平台财务已向卖家放款并发送评价卡", Category: "放款", Required: true, Hint: "提醒买家妥善保存合同与售后包赔凭证"},
		)
	case StageCanceled:
		checklist = append(checklist,
			ChecklistItem{ID: "cancel_refund", Title: "核对取消原因并确认买家托管资金原路退回", Category: "取消", Required: true, Hint: "留存群内取消确认记录"},
		)
	}

	drafts := buildStageReplyDrafts(stage, gameName, prodTag, orderTag, priceYuan)

	riskTips := []string{
		"请全程在游选群内完成沟通与凭证留存，严禁引导站外转账。",
	}
	if priceCents >= 100000 {
		riskTips = append(riskTips, fmt.Sprintf("高额订单（¥%s）：建议完成双录截屏并强制校验法大大合同双签。", priceYuan))
	}
	if len(snapshot) > 0 && strings.Contains(strings.ToLower(string(snapshot)), "二次") {
		riskTips = append(riskTips, "商品快照含「二次」关键字，验号时请务必确认二次实名冷却期。")
	}

	return CopilotPack{
		Stage:       stage,
		StageLabel:  StageLabel(stage),
		GameAlias:   gameAlias,
		ProductCode: productCode,
		Checklist:   checklist,
		ReplyDrafts: drafts,
		RiskTips:    riskTips,
	}
}

func buildStageReplyDrafts(stage int, gameName, prodTag, orderTag, priceYuan string) []ReplyDraft {
	switch stage {
	case StageLocked:
		return []ReplyDraft{
			{ID: "d_lock_welcome", Title: "群开场白", Tone: "professional", Content: fmt.Sprintf("您好，欢迎进入游选群！订单号：%s，商品：%s（%s，¥%s）。我是您的专属交易专员，请认准站内群交易，切勿私下转账。", orderTag, prodTag, gameName, priceYuan)},
			{ID: "d_lock_seller", Title: "提醒卖家配合上号", Tone: "friendly", Content: "请卖家确认当前账号已下线，并将临时验号方式发送给我，我将立即为您安排官方验号并同步截图给买家。"},
			{ID: "d_lock_buyer", Title: "安抚买家等待验号", Tone: "friendly", Content: "买家您好，资金已由平台安全托管。我们正在对接卖家提取账号进行逐项核验，预计 5-10 分钟内给您同步验号报告。"},
		}
	case StageVerify:
		return []ReplyDraft{
			{ID: "d_verify_start", Title: "开始验号通知", Tone: "professional", Content: fmt.Sprintf("已进入【验号阶段】，我正在核查 %s 账号（%s）的大区、高价值资产、信誉分及处罚记录，请双方稍候。", gameName, prodTag)},
			{ID: "d_verify_pass", Title: "验号无误确认", Tone: "professional", Content: "验号已完成！账号核心资产、段位及安全记录均与商品详情一致。请买家确认无异议，确认后我们将立即推进【换绑阶段】。"},
			{ID: "d_verify_diff", Title: "发现细微差异沟通", Tone: "neutral", Content: "验号过程中发现部分细节与上架截图存在轻微差异，已整理截图发送在群内，请买家核对是否接受，或由卖家补充说明。"},
		}
	case StageRebind:
		return []ReplyDraft{
			{ID: "d_rebind_guide", Title: "引导解绑换绑", Tone: "professional", Content: "已进入【换绑阶段】！请卖家配合接收解绑验证码，随后我们同步换绑为买家的手机号与安全邮箱，全程请勿断开群聊。"},
			{ID: "d_rebind_done", Title: "换绑完成提醒改密", Tone: "friendly", Content: "密保手机与绑定信息已更换至买家名下，请买家立即修改登录密码、清理旧设备登录态并上号复核，确认无误后我们进入【签约阶段】。"},
			{ID: "d_rebind_safety", Title: "换绑安全提示", Tone: "professional", Content: "温馨提示：请勿在非官方链接输入验证码，所有换绑验证码仅在当前群内核对使用。"},
		}
	case StageContract:
		return []ReplyDraft{
			{ID: "d_contract_send", Title: "提醒签署法大大合同", Tone: "professional", Content: fmt.Sprintf("已进入【电子合同签约阶段】，我已在群内下发订单 %s 的法大大电子担保/包赔合同卡片，请买卖双方点击卡片完成实名签署。", orderTag)},
			{ID: "d_contract_check", Title: "催促另一方签署", Tone: "friendly", Content: "目前已有其中一方完成电子合同签署，请另一方尽快点击群内合同卡片完成签章，双方签章生效后立即安排放款。"},
			{ID: "d_contract_ready", Title: "签约完成准备放款", Tone: "professional", Content: "双方电子合同均已签章生效，平台正在校验放款流程，请卖家稍候查收货款。"},
		}
	case StagePayout:
		return []ReplyDraft{
			{ID: "d_payout_done", Title: "放款完成结单", Tone: "friendly", Content: fmt.Sprintf("恭喜！订单 %s（¥%s）已完成放款结单。电子合同与包赔保障已自动归档至个人中心，欢迎点击下方评价卡对本次服务打分！", orderTag, priceYuan)},
			{ID: "d_payout_after", Title: "售后保障提醒", Tone: "professional", Content: "后续使用中如有任何账号异常或售后问题，凭订单号与电子合同随时联系游选官方客服，我们将按包赔协议第一时间为您处理。"},
			{ID: "d_payout_thanks", Title: "礼貌道别", Tone: "friendly", Content: "感谢选择游选平台，祝您游戏愉快，如有需要随时联系我们！"},
		}
	default:
		return []ReplyDraft{
			{ID: "d_cancel_notice", Title: "交易取消退款说明", Tone: "professional", Content: fmt.Sprintf("订单 %s 已按双方确认取消，平台托管资金将原路退回买家账户（一般 1-5 分钟内到账）。如有疑问可随时联系官方客服。", orderTag)},
			{ID: "d_cancel_reselect", Title: "推荐重新选号", Tone: "friendly", Content: "如果您仍需挑选同类高性价比账号，随时告诉我您的预算和核心皮肤要求，AI 助理和人工专员都可以继续为您推荐！"},
			{ID: "d_cancel_close", Title: "结束服务", Tone: "neutral", Content: "本次担保服务已结束，感谢您的理解与配合。"},
		}
	}
}

func (s *Service) generateAndStoreAIReply(ctx context.Context, conv ConversationRecord, prodCtx *ProductContext, question string) (RoomMessage, error) {
	snippets, _ := s.store.SearchKnowledgeSnippets(ctx, question, 3)

	replyText := buildDeterministicAIReply(prodCtx, question, snippets)
	if s.ai != nil && strings.TrimSpace(question) != "" {
		var kbBuf strings.Builder
		for _, sn := range snippets {
			kbBuf.WriteString(fmt.Sprintf("- %s: %s\n", sn.Title, truncateText(sn.Content, 300)))
		}
		sysPrompt := `你是游选游戏账号交易平台的 L1 AI 售前与担保助理。回答要简洁、准确、专业、用中文：
1. 结合当前商品信息和知识库内容直接解答买家问题；
2. 严禁承诺未经核实的私下优惠，遇复杂议价/验号/纠纷引导买家点击「转真人 / 拉起交易群聊」；
3. 提醒认准平台官方工号核验与站内担保交易。`
		userPrompt := fmt.Sprintf("商品信息：%s\n知识库参考：\n%s\n买家问题：%s", mustCompactJSON(prodCtx), kbBuf.String(), question)

		aiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if llmOut, err := s.ai.CompletionRaw(aiCtx, sysPrompt, userPrompt); err == nil && strings.TrimSpace(llmOut) != "" {
			replyText = strings.TrimSpace(llmOut)
		}
	}

	botID, err := s.store.GetAIBotOrSystemUserID(ctx)
	if err != nil || botID <= 0 {
		botID = conv.ContactID
	}

	kbTitles := make([]string, 0, len(snippets))
	for _, sn := range snippets {
		if sn.Title != "" {
			kbTitles = append(kbTitles, sn.Title)
		}
	}
	meta, _ := json.Marshal(map[string]any{
		"yx_sender_role": RoleAIBot,
		"yx_kb_hits":     kbTitles,
	})
	msg, err := s.store.InsertMessage(ctx, conv.ID, "outgoing", "sent", "text", replyText, replyText, botID, "agent", false, meta)
	if err != nil {
		return msg, err
	}
	msg.ConversationUUID = conv.UUID
	return msg, nil
}

func buildDeterministicAIReply(prodCtx *ProductContext, question string, snippets []KnowledgeSnippet) string {
	q := strings.TrimSpace(question)
	var b strings.Builder

	if q == "" {
		b.WriteString("您好，我是游选 AI 客服助理，7×24 小时秒答！")
		if prodCtx != nil && prodCtx.Title != "" {
			b.WriteString(fmt.Sprintf("\n当前咨询商品：【%s】", prodCtx.Title))
			if prodCtx.ProductCode != "" {
				b.WriteString(fmt.Sprintf("（编号 %s）", prodCtx.ProductCode))
			}
			if prodCtx.PriceCents > 0 {
				b.WriteString(fmt.Sprintf("，标价 ¥%.2f", float64(prodCtx.PriceCents)/100.0))
			}
			if prodCtx.InsuranceLabel != "" {
				b.WriteString(fmt.Sprintf("，保障：%s", prodCtx.InsuranceLabel))
			}
			b.WriteString("。")
		}
		b.WriteString("\n您可以直接询问账号详情、验号/换绑流程、找回包赔规则，或随时点击「转人工/建立交易群聊」由官方交易专员一对一跟进。")
		return b.String()
	}

	lower := strings.ToLower(q)
	switch {
	case strings.Contains(q, "包赔") || strings.Contains(q, "找回") || strings.Contains(q, "安全"):
		b.WriteString("关于找回包赔与账号安全：游选提供平台找回包赔服务，交易全程在平台群内完成验号、换绑并签署法大大实名电子合同；若保障期内发生恶意找回，平台按合同约定赔付。")
	case strings.Contains(q, "流程") || strings.Contains(q, "验号") || strings.Contains(q, "换绑") || strings.Contains(q, "怎么买"):
		b.WriteString("游选标准担保交易共 5 步：① 拍下锁号资金托管 → ② 专员上号验号并出截图 → ③ 协助买卖双方完成换绑改密 → ④ 双方签署法大大电子合同 → ⑤ 确认无误放款结单。")
	case strings.Contains(q, "砍价") || strings.Contains(q, "便宜") || strings.Contains(q, "最低") || strings.Contains(q, "优惠"):
		b.WriteString("如需议价或确认卖家底价，我可以帮您一键转接真人售前专员并邀请卖家进群沟通，点击下方「转人工 / 进群」即可无缝衔接，无需重复说明问题。")
	case strings.Contains(q, "真假") || strings.Contains(q, "骗") || strings.Contains(q, "工号") || strings.Contains(lower, "qq") || strings.Contains(q, "微信"):
		b.WriteString("防诈骗提醒：游选所有官方交易均在站内群完成，绝不要求私下转账或扫码！您可在页面「官方客服核验」输入客服工号（如 YX-8801）、QQ 或微信号即时核验真伪。")
	default:
		if prodCtx != nil && prodCtx.Title != "" {
			b.WriteString(fmt.Sprintf("已收到您对【%s】的咨询", prodCtx.Title))
			if prodCtx.PriceCents > 0 {
				b.WriteString(fmt.Sprintf("（¥%.2f）", float64(prodCtx.PriceCents)/100.0))
			}
			b.WriteString("。")
		} else {
			b.WriteString("已收到您的问题。")
		}
		if len(prodCtxHighlights(prodCtx)) > 0 {
			b.WriteString("该账号核心亮点：" + strings.Join(prodCtxHighlights(prodCtx), "、") + "。")
		}
		b.WriteString("如需人工上号复核或立即建群担保交易，可随时点击「转人工 / 建立交易群聊」。")
	}

	if len(snippets) > 0 {
		b.WriteString(fmt.Sprintf("\n\n【知识库参考·%s】%s", firstNonEmpty(snippets[0].Title, "交易指南"), truncateText(snippets[0].Content, 160)))
	}
	return b.String()
}

func (s *Service) resolvePartyUser(ctx context.Context, p PartyInput, fallbackName string) (UserRecord, error) {
	if p.UserID > 0 {
		return s.store.GetUserByID(ctx, p.UserID)
	}
	return s.store.FindOrCreateContactUser(ctx, p.ExternalUserID, firstNonEmpty(p.Name, fallbackName), p.Email)
}

// Messages from the bot remain in history after a human takes over.
// A fresh install may use the same system user for both bot and agent.
func (s *Service) removeAIFromParticipants(ctx context.Context, convID int64) error {
	participants, err := s.store.ListActiveParticipants(ctx, convID)
	if err != nil {
		return wrapStoreErr(err)
	}
	for _, participant := range participants {
		if participant.Role == RoleAIBot {
			if err := s.store.RemoveParticipant(ctx, convID, participant.UserID); err != nil {
				return wrapStoreErr(err)
			}
		}
	}
	return nil
}

func (s *Service) hydrateParticipantOnline(participants []Participant) {
	if s.hub == nil || len(participants) == 0 {
		return
	}
	ids := make([]int, 0, len(participants))
	for _, p := range participants {
		ids = append(ids, p.UserID)
	}
	onlineMap := s.hub.ParticipantOnlineStatus(ids)
	for i := range participants {
		participants[i].Online = onlineMap[participants[i].UserID]
	}
}

func (s *Service) broadcastRoomEvent(convUUID string, participants []Participant, eventType string, data any) {
	if s.hub == nil {
		return
	}
	ids := make([]int, 0, len(participants))
	for _, p := range participants {
		ids = append(ids, p.UserID)
	}
	s.hub.BroadcastToRoom(convUUID, ids, wsmodels.Event{
		Type:             eventType,
		ConversationUUID: convUUID,
		Data:             data,
	})
}

func extractSessionMode(meta json.RawMessage, hasRoom bool, hasAssignedAgent bool) string {
	if len(meta) > 0 {
		var m map[string]any
		if err := json.Unmarshal(meta, &m); err == nil {
			if mode, ok := m["yx_mode"].(string); ok && mode != "" {
				return mode
			}
		}
	}
	if hasRoom {
		return SessionModeEscrow
	}
	if hasAssignedAgent {
		return SessionModeHuman
	}
	return SessionModeAI
}

func extractProductContext(meta json.RawMessage) *ProductContext {
	if len(meta) == 0 {
		return nil
	}
	var wrapper struct {
		ContextLink *ProductContext `json:"yx_context_link"`
	}
	if err := json.Unmarshal(meta, &wrapper); err != nil {
		return nil
	}
	return wrapper.ContextLink
}

func extractEvaluation(meta json.RawMessage) *EvalRecord {
	if len(meta) == 0 {
		return nil
	}
	var wrapper struct {
		Evaluation *EvalRecord `json:"yx_evaluation"`
	}
	if err := json.Unmarshal(meta, &wrapper); err != nil {
		return nil
	}
	return wrapper.Evaluation
}

func normalizeGameAlias(alias string) string {
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		return "generic"
	}
	r := []rune(trimmed)
	if len(r) > 32 {
		return string(r[:32])
	}
	return trimmed
}

func mergeConvMeta(existing json.RawMessage, updates map[string]any) json.RawMessage {
	m := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &m)
	}
	for k, v := range updates {
		if v == nil {
			continue
		}
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return json.RawMessage(b)
}

func prodCtxHighlights(p *ProductContext) []string {
	if p == nil {
		return nil
	}
	return p.Highlights
}

func gameDisplayName(alias string) string {
	trimmed := strings.TrimSpace(alias)
	switch strings.ToLower(trimmed) {
	case "wzry", "kog":
		return "王者荣耀"
	case "hpjy", "pubgm":
		return "和平精英"
	case "ys", "yuanshen", "genshin":
		return "原神"
	case "hyrz", "naruto":
		return "火影忍者"
	case "sjz", "delta", "sjzxd":
		return "三角洲行动"
	case "lol":
		return "英雄联盟"
	case "lolm":
		return "英雄联盟手游"
	case "val", "valorant", "wmqy", "wwqy":
		return "无畏契约"
	case "mc", "mingchao", "ww":
		return "鸣潮"
	case "sr", "bt", "hsr", "xqtd":
		return "崩坏：星穹铁道"
	case "zzz", "jql":
		return "绝区零"
	case "cf":
		return "穿越火线"
	case "cfm":
		return "穿越火线：枪战王者"
	case "yj", "yjwj", "naraka":
		return "永劫无间"
	case "yjm":
		return "永劫无间手游"
	case "csgo", "cs2":
		return "CS2"
	case "dnf":
		return "地下城与勇士"
	case "dnfm":
		return "地下城与勇士：起源"
	case "jcc", "jcczz":
		return "金铲铲之战"
	case "dwrg":
		return "第五人格"
	case "nsh", "nysh":
		return "逆水寒"
	case "mhxy":
		return "梦幻西游"
	case "", "generic":
		return "游戏账号"
	default:
		return trimmed
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func mustCompactJSON(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func wrapStoreErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(envelope.Error); ok {
		return err
	}
	if errors.Is(err, ErrNotFound) {
		return envelope.NewError(envelope.NotFoundError, "resource not found", nil)
	}
	return envelope.NewError(envelope.GeneralError, err.Error(), nil)
}
