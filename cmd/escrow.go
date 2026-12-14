package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/escrow"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/fasthttp/websocket"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// publicEscrowCORS attaches permissive CORS headers for cross-origin public
// escrow & staff-verification calls from youxi-web-v3.
func publicEscrowCORS(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		setEscrowCORSHeaders(r)
		if string(r.RequestCtx.Method()) == fasthttp.MethodOptions {
			r.RequestCtx.SetStatusCode(fasthttp.StatusNoContent)
			return nil
		}
		return handler(r)
	}
}

func handleEscrowCORSOptions(r *fastglue.Request) error {
	setEscrowCORSHeaders(r)
	r.RequestCtx.SetStatusCode(fasthttp.StatusNoContent)
	return nil
}

func setEscrowCORSHeaders(r *fastglue.Request) {
	origin := string(r.RequestCtx.Request.Header.Peek("Origin"))
	if origin == "" {
		origin = "*"
	}
	r.RequestCtx.Response.Header.Set("Access-Control-Allow-Origin", origin)
	r.RequestCtx.Response.Header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	r.RequestCtx.Response.Header.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-CSRFTOKEN, X-Escrow-Open-Key, X-Escrow-Dev-Open")
	r.RequestCtx.Response.Header.Set("Vary", "Origin")
}

// escrowOpenAuth accepts an explicit open-integration key for trade backend
// webhooks, or falls back to standard LibreDesk API token/session auth.
// When escrow.open_api_key (or LIBREDESK_ESCROW_OPEN_API_KEY) is configured,
// only a constant-time match of X-Escrow-Open-Key or authenticated agent access
// is permitted; X-Escrow-Dev-Open cannot bypass a configured key.
func escrowOpenAuth(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		setEscrowCORSHeaders(r)
		app := r.Context.(*App)

		openKeyHdr := strings.TrimSpace(string(r.RequestCtx.Request.Header.Peek("X-Escrow-Open-Key")))
		configuredKey := strings.TrimSpace(ko.String("escrow.open_api_key"))
		if configuredKey == "" {
			configuredKey = strings.TrimSpace(os.Getenv("LIBREDESK_ESCROW_OPEN_API_KEY"))
		}
		if configuredKey != "" {
			if openKeyHdr != "" && subtle.ConstantTimeCompare([]byte(openKeyHdr), []byte(configuredKey)) == 1 {
				return handler(r)
			}
		} else {
			devOpenHdr := strings.TrimSpace(string(r.RequestCtx.Request.Header.Peek("X-Escrow-Dev-Open")))
			isDev := strings.EqualFold(ko.String("app.env"), "dev") || strings.EqualFold(os.Getenv("LIBREDESK_ESCROW_DEV_OPEN"), "true")
			if isDev && (strings.EqualFold(devOpenHdr, "true") || devOpenHdr == "1") {
				return handler(r)
			}
		}

		if app != nil && app.auth != nil && app.user != nil && app.helpcenter != nil {
			if user, err := authenticateUser(r, app); err == nil && user.ID > 0 {
				r.RequestCtx.SetUserValue("user", amodels.User{
					ID:        user.ID,
					Email:     user.Email.String,
					FirstName: user.FirstName,
					LastName:  user.LastName,
				})
				return handler(r)
			}
		}

		return r.SendErrorEnvelope(http.StatusUnauthorized, "unauthorized open escrow request", nil, envelope.UnauthorizedError)
	}
}

func currentActorID(r *fastglue.Request) int {
	if u, ok := r.RequestCtx.UserValue("user").(amodels.User); ok {
		return u.ID
	}
	return 0
}

func pathParamString(r *fastglue.Request, key string) string {
	v, _ := r.RequestCtx.UserValue(key).(string)
	return strings.TrimSpace(v)
}

// GET /api/v1/public/staff/verify?code=YX-8801&qq=...&wx=...
func handlePublicStaffVerify(r *fastglue.Request) error {
	app := r.Context.(*App)
	code := string(r.RequestCtx.QueryArgs().Peek("code"))
	qq := string(r.RequestCtx.QueryArgs().Peek("qq"))
	wx := string(r.RequestCtx.QueryArgs().Peek("wx"))

	res, err := app.escrow.VerifyStaffIdentity(app.ctx, code, qq, wx)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/public/escrow/session
func handlePublicEscrowSession(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req escrow.PublicSessionInput
	if len(r.RequestCtx.PostBody()) > 0 {
		if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
		}
	}
	res, err := app.escrow.EnsurePublicSupportSession(app.ctx, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/public/escrow/session/{uuid}
func handlePublicGetEscrowSession(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	res, err := app.escrow.GetPublicSupportSession(app.ctx, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/public/escrow/session/{uuid}/messages
func handlePublicEscrowSessionMessage(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.PublicSessionMessageInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	res, err := app.escrow.SendPublicSessionMessage(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/public/escrow/session/{uuid}/handoff
func handlePublicEscrowSessionHandoff(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.HandoffToEscrowInput
	if len(r.RequestCtx.PostBody()) > 0 {
		if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
		}
	}
	req.ConversationUUID = uuid
	res, err := app.escrow.HandoffToEscrow(app.ctx, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/public/escrow/session/{uuid}/evaluate
func handlePublicEscrowSessionEvaluate(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.PublicEvaluateInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	res, err := app.escrow.SubmitPublicEvaluation(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/public/escrow/session/{uuid}/ws and GET /ws/escrow/{uuid}
// Upgrades a public buyer/escrow session WebSocket that receives real-time
// escrow_message, escrow_card, escrow_stage_update, escrow_handoff, and
// escrow_participant_update broadcasts for the given conversation UUID.
func handlePublicEscrowWS(r *fastglue.Request, hub *ws.Hub) error {
	app := r.Context.(*App)
	convUUID := pathParamString(r, "uuid")
	if convUUID == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}

	state, err := app.escrow.GetPublicSupportSession(app.ctx, convUUID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err := widgetUpgrader.Upgrade(r.RequestCtx, func(conn *websocket.Conn) {
		c := &ws.Client{
			ID:   0,
			Hub:  hub,
			Conn: conn,
			Send: make(chan wsmodels.WSMessage, 128),
		}
		hub.SubscribePublicRoom(c, convUUID)
		defer func() {
			hub.UnsubscribePublicRoom(c)
			_ = conn.Close()
		}()

		// Push initial connected state snapshot.
		if initPayload, mErr := json.Marshal(wsmodels.Event{
			Type:             "connected",
			ConversationUUID: convUUID,
			Data: map[string]any{
				"mode":         state.Mode,
				"room":         state.Room,
				"participants": state.Participants,
				"evaluation":   state.Evaluation,
			},
		}); mErr == nil {
			c.SendMessage(initPayload, websocket.TextMessage)
		}

		// Read loop handles heartbeats and optional inbound public messages.
		go func() {
			conn.SetReadLimit(64 << 10)
			_ = conn.SetReadDeadline(time.Now().Add(65 * time.Second))
			conn.SetPongHandler(func(string) error {
				return conn.SetReadDeadline(time.Now().Add(65 * time.Second))
			})
			for {
				msgType, raw, rErr := conn.ReadMessage()
				if rErr != nil || msgType != websocket.TextMessage {
					break
				}
				_ = conn.SetReadDeadline(time.Now().Add(65 * time.Second))
				trimmed := strings.TrimSpace(string(raw))
				if trimmed == "ping" {
					c.SendMessage([]byte("pong"), websocket.TextMessage)
					continue
				}
				var frame struct {
					Type string          `json:"type"`
					Data json.RawMessage `json:"data"`
				}
				if json.Unmarshal(raw, &frame) != nil {
					continue
				}
				switch frame.Type {
				case "ping":
					c.SendMessage([]byte(`{"type":"pong"}`), websocket.TextMessage)
				case "message":
					var msgIn escrow.PublicSessionMessageInput
					if json.Unmarshal(frame.Data, &msgIn) == nil && strings.TrimSpace(msgIn.Content) != "" {
						_, _ = app.escrow.SendPublicSessionMessage(app.ctx, convUUID, msgIn)
					}
				}
			}
			hub.UnsubscribePublicRoom(c)
			_ = conn.Close()
		}()

		c.Serve()
	}); err != nil {
		app.lo.Error("error upgrading public escrow websocket", "conversation_uuid", convUUID, "error", err)
	}
	return nil
}

// POST /api/v1/open/escrow/rooms
func handleOpenCreateEscrowRoom(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req escrow.CreateEscrowRoomInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	res, err := app.escrow.CreateEscrowRoom(app.ctx, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/open/escrow/rooms/{uuid}/messages
func handleOpenEscrowRoomMessage(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.OpenParticipantMessageInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	res, err := app.escrow.SendOpenParticipantMessage(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/conversations/{uuid}/handoff-escrow
func handleEscrowHandoff(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.HandoffToEscrowInput
	if len(r.RequestCtx.PostBody()) > 0 {
		if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
		}
	}
	req.ConversationUUID = uuid
	res, err := app.escrow.HandoffToEscrow(app.ctx, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/conversations/{uuid}/escrow
func handleGetEscrowRoom(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	res, err := app.escrow.GetEscrowRoomDetail(app.ctx, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// PUT /api/v1/conversations/{uuid}/escrow/stage
func handleAdvanceEscrowStage(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.AdvanceStageInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	req.ActorID = currentActorID(r)
	res, err := app.escrow.AdvanceEscrowStage(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/conversations/{uuid}/escrow/cards
func handleSendEscrowCard(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.SendCardInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	req.SenderID = currentActorID(r)
	res, err := app.escrow.SendStructuredCard(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/conversations/{uuid}/escrow/participants
func handleAddEscrowParticipant(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.AddParticipantInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	req.ActorID = currentActorID(r)
	res, err := app.escrow.AddParticipant(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// PUT /api/v1/conversations/{uuid}/escrow/participants/{userId}/mute
func handleMuteEscrowParticipant(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	userID, err := strconv.Atoi(pathParamString(r, "userId"))
	if uuid == "" || err != nil || userID <= 0 {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "valid conversation uuid and userId are required", nil))
	}
	var body struct {
		IsMuted *bool `json:"is_muted"`
		Muted   *bool `json:"muted"`
	}
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &body); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	muted := true
	if body.IsMuted != nil {
		muted = *body.IsMuted
	} else if body.Muted != nil {
		muted = *body.Muted
	}
	res, err := app.escrow.MuteParticipant(app.ctx, uuid, userID, muted)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// DELETE /api/v1/conversations/{uuid}/escrow/participants/{userId}
func handleRemoveEscrowParticipant(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	userID, err := strconv.Atoi(pathParamString(r, "userId"))
	if uuid == "" || err != nil || userID <= 0 {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "valid conversation uuid and userId are required", nil))
	}
	if err := app.escrow.RemoveParticipant(app.ctx, uuid, userID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// PUT /api/v1/conversations/{uuid}/escrow/transfer
func handleTransferEscrowRoom(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	var req escrow.TransferRoomInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	req.ActorID = currentActorID(r)
	res, err := app.escrow.TransferEscrowRoom(app.ctx, uuid, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/conversations/{uuid}/escrow/copilot
func handleGetEscrowCopilot(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := pathParamString(r, "uuid")
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "conversation uuid is required", nil))
	}
	res, err := app.escrow.GenerateCopilotPack(app.ctx, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/escrow/alerts?threshold_minutes=30
func handleGetEscrowAlerts(r *fastglue.Request) error {
	app := r.Context.(*App)
	threshold, _ := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("threshold_minutes")))
	if threshold <= 0 {
		threshold = 30
	}
	res, err := app.escrow.ListTimeoutAlerts(app.ctx, threshold)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// GET /api/v1/escrow/staff
func handleListEscrowStaff(r *fastglue.Request) error {
	app := r.Context.(*App)
	res, err := app.escrow.ListStaffIdentities(app.ctx)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}

// POST /api/v1/escrow/staff
func handleUpsertEscrowStaff(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req escrow.UpsertStaffInput
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "invalid JSON payload", nil))
	}
	if req.UserID <= 0 {
		req.UserID = currentActorID(r)
	}
	res, err := app.escrow.UpsertStaffIdentity(app.ctx, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(res)
}
