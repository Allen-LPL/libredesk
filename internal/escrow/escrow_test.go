package escrow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/zerodha/logf"
)

// memoryStore is a deterministic in-memory implementation of Store for unit tests.
type memoryStore struct {
	nextUserID int
	nextConvID int64
	nextMsgID  int64
	nextPartID int64
	nextStaff  int64

	users        map[int]UserRecord
	extUsers     map[string]int
	convsByID    map[int64]ConversationRecord
	convsByUUID  map[string]int64
	messages     map[int64][]RoomMessage
	participants map[int64]map[int]*Participant
	rooms        map[int64]EscrowRoom
	staff        map[string]StaffIdentity
	kbSnippets   []KnowledgeSnippet
}

func newMemoryStore() *memoryStore {
	s := &memoryStore{
		nextUserID:   100,
		nextConvID:   1,
		nextMsgID:    1,
		nextPartID:   1,
		nextStaff:    1,
		users:        make(map[int]UserRecord),
		extUsers:     make(map[string]int),
		convsByID:    make(map[int64]ConversationRecord),
		convsByUUID:  make(map[string]int64),
		messages:     make(map[int64][]RoomMessage),
		participants: make(map[int64]map[int]*Participant),
		rooms:        make(map[int64]EscrowRoom),
		staff:        make(map[string]StaffIdentity),
	}
	// Seed default AI bot & 2 agents.
	s.users[1] = UserRecord{ID: 1, Type: "ai_assistant", FirstName: "游严选", LastName: "AI助理", Email: "ai@youxi.local", AvailabilityStatus: "online"}
	s.users[10] = UserRecord{ID: 10, Type: "agent", FirstName: "交易专员", LastName: "小林", Email: "lin@youxi.local", AvailabilityStatus: "online"}
	s.users[11] = UserRecord{ID: 11, Type: "agent", FirstName: "交易专员", LastName: "阿哲", Email: "zhe@youxi.local", AvailabilityStatus: "online"}
	s.users[12] = UserRecord{ID: 12, Type: "agent", FirstName: "主管", LastName: "老周", Email: "zhou@youxi.local", AvailabilityStatus: "online"}
	return s
}

func (m *memoryStore) FindOrCreateContactUser(_ context.Context, extID, name, email string) (UserRecord, error) {
	if extID != "" {
		if id, ok := m.extUsers[extID]; ok {
			return m.users[id], nil
		}
	}
	m.nextUserID++
	first, last := splitDisplayName(name)
	u := UserRecord{
		ID:                 m.nextUserID,
		Type:               "contact",
		FirstName:          first,
		LastName:           last,
		Email:              email,
		AvailabilityStatus: "online",
	}
	m.users[u.ID] = u
	if extID != "" {
		m.extUsers[extID] = u.ID
	}
	return u, nil
}

func (m *memoryStore) GetUserByID(_ context.Context, userID int) (UserRecord, error) {
	u, ok := m.users[userID]
	if !ok {
		return UserRecord{}, ErrNotFound
	}
	return u, nil
}

func (m *memoryStore) FindLeastLoadedAgent(_ context.Context) (*UserRecord, error) {
	load := map[int]int{}
	for _, c := range m.convsByID {
		if c.AssignedUserID != nil {
			load[*c.AssignedUserID]++
		}
	}
	var best *UserRecord
	bestLoad := 1 << 30
	for _, u := range m.users {
		if u.Type != "agent" {
			continue
		}
		l := load[u.ID]
		if best == nil || l < bestLoad || (l == bestLoad && u.ID < best.ID) {
			cp := u
			best = &cp
			bestLoad = l
		}
	}
	return best, nil
}

func (m *memoryStore) GetAIBotOrSystemUserID(_ context.Context) (int, error) {
	return 1, nil
}

func (m *memoryStore) EnsureDefaultEscrowInbox(_ context.Context) (int, error) { return 1, nil }
func (m *memoryStore) GetStatusIDByName(_ context.Context, _ string) (int, error) {
	return 1, nil
}

func (m *memoryStore) CreateConversation(_ context.Context, contactID, inboxID, statusID int, assignedUserID *int, subject string, meta json.RawMessage) (ConversationRecord, error) {
	id := m.nextConvID
	m.nextConvID++
	uuid := fmt.Sprintf("conv-uuid-%d", id)
	now := time.Now().UTC()
	conv := ConversationRecord{
		ID:              id,
		UUID:            uuid,
		ReferenceNumber: fmt.Sprintf("YX%d", 1000+id),
		ContactID:       contactID,
		AssignedUserID:  assignedUserID,
		InboxID:         inboxID,
		StatusID:        statusID,
		StatusName:      "Open",
		Subject:         subject,
		Meta:            meta,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	m.convsByID[id] = conv
	m.convsByUUID[uuid] = id
	return conv, nil
}

func (m *memoryStore) GetConversationByUUID(_ context.Context, uuid string) (ConversationRecord, error) {
	id, ok := m.convsByUUID[uuid]
	if !ok {
		return ConversationRecord{}, ErrNotFound
	}
	return m.convsByID[id], nil
}

func (m *memoryStore) UpdateConversationMeta(_ context.Context, convID int64, meta json.RawMessage) error {
	c, ok := m.convsByID[convID]
	if !ok {
		return ErrNotFound
	}
	c.Meta = meta
	c.UpdatedAt = time.Now().UTC()
	m.convsByID[convID] = c
	return nil
}

func (m *memoryStore) AssignConversationAgent(_ context.Context, convID int64, agentID int) error {
	c, ok := m.convsByID[convID]
	if !ok {
		return ErrNotFound
	}
	id := agentID
	c.AssignedUserID = &id
	c.UpdatedAt = time.Now().UTC()
	m.convsByID[convID] = c
	return nil
}

func (m *memoryStore) UpdateConversationStatus(_ context.Context, convID int64, statusID int) error {
	c, ok := m.convsByID[convID]
	if !ok {
		return ErrNotFound
	}
	c.StatusID = statusID
	m.convsByID[convID] = c
	return nil
}

func (m *memoryStore) InsertMessage(_ context.Context, convID int64, msgType, status, contentType, content, textContent string, senderID int, senderType string, private bool, meta json.RawMessage) (RoomMessage, error) {
	id := m.nextMsgID
	m.nextMsgID++
	msg := RoomMessage{
		ID:               id,
		UUID:             fmt.Sprintf("msg-uuid-%d", id),
		ConversationID:   convID,
		ConversationUUID: m.convsByID[convID].UUID,
		Type:             msgType,
		Status:           status,
		Private:          private,
		Content:          content,
		TextContent:      textContent,
		ContentType:      contentType,
		SenderID:         senderID,
		SenderType:       senderType,
		Meta:             meta,
		CreatedAt:        time.Now().UTC(),
	}
	if u, ok := m.users[senderID]; ok {
		msg.SenderName = u.DisplayName()
	}
	msg.ExtractSenderRole()
	m.messages[convID] = append(m.messages[convID], msg)
	return msg, nil
}

func (m *memoryStore) UpdateMessageMeta(_ context.Context, messageID int64, meta json.RawMessage) error {
	for convID, list := range m.messages {
		for i := range list {
			if list[i].ID == messageID {
				list[i].Meta = meta
				m.messages[convID] = list
				return nil
			}
		}
	}
	return ErrNotFound
}

func (m *memoryStore) ListRecentMessages(_ context.Context, convID int64, limit int) ([]RoomMessage, error) {
	all := m.messages[convID]
	if limit > 0 && len(all) > limit {
		all = all[len(all)-limit:]
	}
	out := make([]RoomMessage, len(all))
	copy(out, all)
	return out, nil
}

func (m *memoryStore) UpsertParticipant(_ context.Context, convID int64, userID int, role string) (Participant, error) {
	if m.participants[convID] == nil {
		m.participants[convID] = make(map[int]*Participant)
	}
	u := m.users[userID]
	p := &Participant{
		ID:                 m.nextPartID,
		ConversationID:     convID,
		UserID:             userID,
		Role:               role,
		IsMuted:            false,
		JoinedAt:           time.Now().UTC(),
		FirstName:          u.FirstName,
		LastName:           u.LastName,
		Email:              u.Email,
		AvailabilityStatus: u.AvailabilityStatus,
	}
	m.nextPartID++
	p.PopulateDisplayName()
	m.participants[convID][userID] = p
	return *p, nil
}

func (m *memoryStore) ListActiveParticipants(_ context.Context, convID int64) ([]Participant, error) {
	out := make([]Participant, 0)
	for _, p := range m.participants[convID] {
		if p.LeftAt == nil {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (m *memoryStore) GetActiveParticipant(_ context.Context, convID int64, userID int) (*Participant, error) {
	if m.participants[convID] == nil {
		return nil, nil
	}
	p, ok := m.participants[convID][userID]
	if !ok || p.LeftAt != nil {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

func (m *memoryStore) SetParticipantMuted(_ context.Context, convID int64, userID int, muted bool) error {
	if m.participants[convID] == nil || m.participants[convID][userID] == nil || m.participants[convID][userID].LeftAt != nil {
		return ErrNotFound
	}
	m.participants[convID][userID].IsMuted = muted
	return nil
}

func (m *memoryStore) RemoveParticipant(_ context.Context, convID int64, userID int) error {
	if m.participants[convID] == nil || m.participants[convID][userID] == nil || m.participants[convID][userID].LeftAt != nil {
		return ErrNotFound
	}
	now := time.Now().UTC()
	m.participants[convID][userID].LeftAt = &now
	return nil
}

func (m *memoryStore) UpsertEscrowRoom(_ context.Context, room EscrowRoom) (EscrowRoom, error) {
	if room.UpdatedAt.IsZero() {
		room.UpdatedAt = time.Now().UTC()
	}
	if room.EscrowStage == 0 {
		room.EscrowStage = StageLocked
	}
	room.StageLabel = StageLabel(room.EscrowStage)
	m.rooms[room.ConversationID] = room
	return room, nil
}

func (m *memoryStore) GetEscrowRoomByConvID(_ context.Context, convID int64) (*EscrowRoom, error) {
	r, ok := m.rooms[convID]
	if !ok {
		return nil, nil
	}
	r.StageLabel = StageLabel(r.EscrowStage)
	return &r, nil
}

func (m *memoryStore) GetEscrowRoomByOrderNo(_ context.Context, orderNo string) (*EscrowRoom, error) {
	for _, r := range m.rooms {
		if r.OrderNo == orderNo {
			r.StageLabel = StageLabel(r.EscrowStage)
			cp := r
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *memoryStore) UpdateEscrowStage(_ context.Context, convID int64, stage int, contractNo *string) (EscrowRoom, error) {
	r, ok := m.rooms[convID]
	if !ok {
		return EscrowRoom{}, ErrNotFound
	}
	r.EscrowStage = stage
	r.StageLabel = StageLabel(stage)
	if contractNo != nil {
		r.ContractNo = contractNo
	}
	r.UpdatedAt = time.Now().UTC()
	m.rooms[convID] = r
	return r, nil
}

func (m *memoryStore) UpdateEscrowHandoffSummary(_ context.Context, convID int64, summary string) error {
	r, ok := m.rooms[convID]
	if !ok {
		return nil
	}
	r.AIHandoffSummary = &summary
	m.rooms[convID] = r
	return nil
}

func (m *memoryStore) UpdateEscrowSnapshot(_ context.Context, convID int64, snapshot json.RawMessage) error {
	r, ok := m.rooms[convID]
	if !ok {
		return nil
	}
	r.Snapshot = snapshot
	m.rooms[convID] = r
	return nil
}

func (m *memoryStore) ListTimeoutAlerts(_ context.Context, thresholdMinutes int) ([]EscrowAlert, error) {
	cutoff := time.Now().UTC().Add(-time.Duration(thresholdMinutes) * time.Minute)
	out := make([]EscrowAlert, 0)
	for _, r := range m.rooms {
		if r.EscrowStage < StageLocked || r.EscrowStage > StageContract {
			continue
		}
		if r.UpdatedAt.After(cutoff) {
			continue
		}
		conv := m.convsByID[r.ConversationID]
		alert := EscrowAlert{
			ConversationID:   r.ConversationID,
			ConversationUUID: conv.UUID,
			OrderNo:          r.OrderNo,
			GameAlias:        r.GameAlias,
			ProductCode:      r.ProductCode,
			PriceCents:       r.PriceCents,
			EscrowStage:      r.EscrowStage,
			StageLabel:       StageLabel(r.EscrowStage),
			StuckMinutes:     int(time.Since(r.UpdatedAt).Minutes()),
			AssignedUserID:   conv.AssignedUserID,
			UpdatedAt:        r.UpdatedAt,
		}
		if conv.AssignedUserID != nil {
			alert.AssignedAgentName = m.users[*conv.AssignedUserID].DisplayName()
		}
		out = append(out, alert)
	}
	return out, nil
}

func (m *memoryStore) FindStaffIdentity(_ context.Context, code, qq, wx string) (*StaffIdentity, error) {
	for _, st := range m.staff {
		if code != "" && strings.EqualFold(st.StaffCode, code) {
			cp := st
			return &cp, nil
		}
		if qq != "" && st.QQNumber != nil && *st.QQNumber == qq {
			cp := st
			return &cp, nil
		}
		if wx != "" && st.WXID != nil && strings.EqualFold(*st.WXID, wx) {
			cp := st
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *memoryStore) FindStaffByUserID(_ context.Context, userID int) (*StaffIdentity, error) {
	for _, st := range m.staff {
		if st.UserID == userID && st.IsActive {
			cp := st
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *memoryStore) UpsertStaffIdentity(_ context.Context, in UpsertStaffInput) (StaffIdentity, error) {
	key := strings.ToUpper(strings.TrimSpace(in.StaffCode))
	active := true
	if in.IsActive != nil {
		active = *in.IsActive
	}
	var qqPtr, wxPtr *string
	if q := strings.TrimSpace(in.QQNumber); q != "" {
		qqPtr = &q
	}
	if w := strings.TrimSpace(in.WXID); w != "" {
		wxPtr = &w
	}
	st := StaffIdentity{
		ID:          m.nextStaff,
		UserID:      in.UserID,
		StaffCode:   key,
		QQNumber:    qqPtr,
		WXID:        wxPtr,
		DisplayName: strings.TrimSpace(in.DisplayName),
		IsActive:    active,
		CreatedAt:   time.Now().UTC(),
	}
	m.nextStaff++
	m.staff[key] = st
	return st, nil
}

func (m *memoryStore) ListStaffIdentities(_ context.Context) ([]StaffIdentity, error) {
	out := make([]StaffIdentity, 0, len(m.staff))
	for _, st := range m.staff {
		out = append(out, st)
	}
	return out, nil
}

func (m *memoryStore) SearchKnowledgeSnippets(_ context.Context, query string, limit int) ([]KnowledgeSnippet, error) {
	out := make([]KnowledgeSnippet, 0, limit)
	for _, sn := range m.kbSnippets {
		if query == "" || strings.Contains(sn.Title, query) || strings.Contains(sn.Content, query) {
			out = append(out, sn)
			if len(out) >= limit {
				break
			}
		}
	}
	if len(out) == 0 && len(m.kbSnippets) > 0 {
		out = append(out, m.kbSnippets[0])
	}
	return out, nil
}

type stubAI struct {
	resp string
	err  error
}

func (s *stubAI) CompletionRaw(_ context.Context, _, _ string) (string, error) {
	return s.resp, s.err
}

// --- Tests ---

func TestStageTransitionsAndLabels(t *testing.T) {
	labels := map[int]string{
		StageLocked:   "锁号",
		StageVerify:   "验号",
		StageRebind:   "换绑",
		StageContract: "签约",
		StagePayout:   "放款",
		StageCanceled: "取消",
	}
	for st, want := range labels {
		if got := StageLabel(st); got != want {
			t.Fatalf("StageLabel(%d) = %q, want %q", st, got, want)
		}
	}

	validPairs := [][2]int{
		{StageLocked, StageVerify},
		{StageVerify, StageRebind},
		{StageRebind, StageContract},
		{StageContract, StagePayout},
		{StageLocked, StageCanceled},
		{StageVerify, StageCanceled},
		{StageRebind, StageCanceled},
		{StageContract, StageCanceled},
	}
	for _, p := range validPairs {
		if !CanTransitionStage(p[0], p[1]) {
			t.Fatalf("expected transition %d -> %d to be valid", p[0], p[1])
		}
	}

	invalidPairs := [][2]int{
		{StageLocked, StageLocked},
		{StageLocked, StageRebind},
		{StageLocked, StagePayout},
		{StageVerify, StageLocked},
		{StagePayout, StageCanceled},
		{StagePayout, StageLocked},
		{StageCanceled, StageLocked},
		{StageLocked, 99},
	}
	for _, p := range invalidPairs {
		if CanTransitionStage(p[0], p[1]) {
			t.Fatalf("expected transition %d -> %d to be rejected", p[0], p[1])
		}
	}
}

func TestValidateAllFiveStructuredCards(t *testing.T) {
	cases := []struct {
		name     string
		cardType string
		payload  string
		wantErr  bool
		contains string
	}{
		{
			name:     "valid handoff summary",
			cardType: CardTypeHandoffSummary,
			payload:  `{"summary":"买家询问王者典藏号包赔","buyer_intent":"高意向锁号","product_code":"WZ-8812","key_questions":["包赔吗？"],"risk_flags":[],"recommended_actions":["进群验号"]}`,
			contains: "[AI上下文交接卡]",
		},
		{
			name:     "invalid handoff empty summary",
			cardType: CardTypeHandoffSummary,
			payload:  `{"summary":"  "}`,
			wantErr:  true,
		},
		{
			name:     "valid order card",
			cardType: CardTypeOrder,
			payload:  `{"order_no":"ORD-2026001","product_code":"WZ-8812","title":"V10全皮肤典藏号","game_alias":"wzry","price_cents":198000,"stage":1,"buyer_name":"张三","seller_name":"李四","insurance_label":"永久包赔"}`,
			contains: "ORD-2026001",
		},
		{
			name:     "invalid order negative price",
			cardType: CardTypeOrder,
			payload:  `{"order_no":"ORD-1","price_cents":-100}`,
			wantErr:  true,
		},
		{
			name:     "valid product card",
			cardType: CardTypeProduct,
			payload:  `{"product_id":42,"product_code":"YS-502","title":"6+5芙宁娜满命号","game_alias":"ys","price_cents":88000,"server_label":"官服","highlights":["满命芙宁娜","无死绑"],"url":"/account/ys/42"}`,
			contains: "YS-502",
		},
		{
			name:     "valid contract card",
			cardType: CardTypeContract,
			payload:  `{"contract_no":"FDD-2026-009","order_no":"ORD-2026001","status":"signing","buyer_signed":true,"seller_signed":false,"sign_url":"https://fdd.example/sign/9"}`,
			contains: "FDD-2026-009",
		},
		{
			name:     "valid eval card",
			cardType: CardTypeEval,
			payload:  `{"order_no":"ORD-2026001","agent_name":"小林","staff_code":"YX-8801","submitted":false,"score":0,"comment":""}`,
			contains: "YX-8801",
		},
		{
			name:     "invalid eval score out of bounds",
			cardType: CardTypeEval,
			payload:  `{"order_no":"ORD-2026001","score":6}`,
			wantErr:  true,
		},
		{
			name:     "unknown card type rejected",
			cardType: "yx_unknown_card",
			payload:  `{"foo":"bar"}`,
			wantErr:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, text, err := ValidateCard(tc.cardType, json.RawMessage(tc.payload))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected validation error, got nil (parsed=%+v)", parsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
			if !strings.Contains(text, tc.contains) {
				t.Fatalf("fallback text %q does not contain %q", text, tc.contains)
			}
			meta, err := BuildCardMeta(tc.cardType, parsed, map[string]any{"yx_sender_role": RoleAgent})
			if err != nil {
				t.Fatalf("BuildCardMeta failed: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(meta, &decoded); err != nil {
				t.Fatalf("failed to decode built meta: %v", err)
			}
			if decoded["yx_card_type"] != tc.cardType {
				t.Fatalf("meta yx_card_type=%v want %s", decoded["yx_card_type"], tc.cardType)
			}
			if decoded["yx_card_payload"] == nil {
				t.Fatal("meta yx_card_payload must be present")
			}
		})
	}
}

func TestCreateEscrowRoomAndFullLifecycleWithWSFanOut(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	lo := logf.New(logf.Opts{})
	hub := ws.NewHub(&lo, nil)
	svc := NewService(store, hub, nil, &lo)

	// Register official staff identity for agent 10 so auto eval card carries staff_code.
	_, err := svc.UpsertStaffIdentity(ctx, UpsertStaffInput{
		UserID:      10,
		StaffCode:   "YX-8801",
		QQNumber:    "88010001",
		WXID:        "yx_staff_8801",
		DisplayName: "金牌专员小林",
	})
	if err != nil {
		t.Fatalf("UpsertStaffIdentity failed: %v", err)
	}

	// Attach agent & supervisor WS clients before room creation.
	agentClient := &ws.Client{ID: 10, Hub: hub, Send: make(chan wsmodels.WSMessage, 16)}
	supervisorClient := &ws.Client{ID: 12, Hub: hub, Send: make(chan wsmodels.WSMessage, 16)}
	hub.AddClient(agentClient)
	hub.AddClient(supervisorClient)

	detail, err := svc.CreateEscrowRoom(ctx, CreateEscrowRoomInput{
		OrderNo:        "ORD-20260501",
		GameAlias:      "wzry",
		ProductID:      9001,
		ProductCode:    "WZ-9001",
		Title:          "苹果QQ区 V10 8典藏 500皮",
		PriceCents:     288000,
		InsuranceLabel: "永久找回包赔",
		Buyer:          PartyInput{ExternalUserID: "buyer_ext_1", Name: "买家小明"},
		Seller:         PartyInput{ExternalUserID: "seller_ext_1", Name: "卖家老王"},
		AgentID:        10,
		SupervisorID:   12,
	})
	if err != nil {
		t.Fatalf("CreateEscrowRoom failed: %v", err)
	}
	if detail.Room == nil || detail.Room.EscrowStage != StageLocked || detail.Room.StageLabel != "锁号" {
		t.Fatalf("unexpected room state: %+v", detail.Room)
	}
	if len(detail.Participants) != 4 {
		t.Fatalf("expected 4 participants (buyer, seller, agent, supervisor), got %d", len(detail.Participants))
	}
	if detail.OrderCardMessage == nil {
		t.Fatal("expected initial yx_order_card message")
	}
	if len(agentClient.Send) != 1 || len(supervisorClient.Send) != 1 {
		t.Fatalf("expected WS fan-out to agent(%d) and supervisor(%d)", len(agentClient.Send), len(supervisorClient.Send))
	}

	// Idempotent call with same OrderNo should return the same room.
	again, err := svc.CreateEscrowRoom(ctx, CreateEscrowRoomInput{OrderNo: "ORD-20260501", GameAlias: "wzry"})
	if err != nil || again.ConversationUUID != detail.ConversationUUID {
		t.Fatalf("expected idempotent room return, got %+v err=%v", again, err)
	}

	// Advance stages 1 -> 2 -> 3 -> 4 -> 5.
	for _, nextStage := range []int{StageVerify, StageRebind, StageContract, StagePayout} {
		res, err := svc.AdvanceEscrowStage(ctx, detail.ConversationUUID, AdvanceStageInput{
			Stage:      nextStage,
			ContractNo: "FDD-9001",
			Note:       "按流程推进",
			ActorID:    10,
		})
		if err != nil {
			t.Fatalf("AdvanceEscrowStage(%d) failed: %v", nextStage, err)
		}
		if res.CurrentStage != nextStage || res.AuditMessage == nil {
			t.Fatalf("unexpected stage advance result: %+v", res)
		}
		if nextStage == StagePayout {
			if res.EvalCardMsg == nil {
				t.Fatal("expected automatic yx_eval_card upon reaching StagePayout(5)")
			}
			if !strings.Contains(string(res.EvalCardMsg.Meta), "YX-8801") {
				t.Fatalf("expected eval card meta to include agent staff code YX-8801, got %s", string(res.EvalCardMsg.Meta))
			}
		}
	}

	// Transitioning after terminal StagePayout must fail with InputError.
	if _, err := svc.AdvanceEscrowStage(ctx, detail.ConversationUUID, AdvanceStageInput{Stage: StageCanceled}); err == nil {
		t.Fatal("expected error transitioning out of terminal StagePayout")
	}
}

func TestPublicSessionAIAndSeamlessHandoffToEscrow(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	store.kbSnippets = []KnowledgeSnippet{
		{ID: 1, Title: "找回包赔说明", Content: "游严选支持永久找回包赔并签署法大大实名电子合同。"},
	}
	lo := logf.New(logf.Opts{})
	hub := ws.NewHub(&lo, nil)
	svc := NewService(store, hub, nil, &lo) // nil AI tests deterministic offline synthesis!

	prod := &ProductContext{
		ProductID:      1088,
		ProductCode:    "WZ-1088",
		Title:          "王者荣耀 V10 荣耀典藏全皮号",
		GameAlias:      "wzry",
		PriceCents:     168000,
		ServerLabel:    "安卓微信区",
		Highlights:     []string{"6颗荣耀水晶", "全限定皮肤"},
		InsuranceLabel: "永久包赔",
	}

	sess, err := svc.EnsurePublicSupportSession(ctx, PublicSessionInput{
		BuyerExternalID: "u_buyer_88",
		BuyerName:       "买家阿杰",
		ContextLink:     prod,
		InitialQuestion: "这个号支持永久包赔吗？防找回怎么保障？",
	})
	if err != nil {
		t.Fatalf("EnsurePublicSupportSession failed: %v", err)
	}
	if sess.Mode != SessionModeAI {
		t.Fatalf("expected initial mode=ai, got %s", sess.Mode)
	}
	if sess.AIReply == nil {
		t.Fatal("expected immediate L1 AI reply")
	}
	if sess.AIReply.SenderRole != RoleAIBot || !strings.Contains(string(sess.AIReply.Meta), `"yx_sender_role":"ai_bot"`) {
		t.Fatalf("expected AI reply tagged with yx_sender_role=ai_bot, got role=%s meta=%s", sess.AIReply.SenderRole, string(sess.AIReply.Meta))
	}
	if !strings.Contains(sess.AIReply.Content, "包赔") {
		t.Fatalf("expected KB-grounded AI reply mentioning 包赔, got %q", sess.AIReply.Content)
	}

	// Send another message containing a risk signal while in AI mode.
	msgRes, err := svc.SendPublicSessionMessage(ctx, sess.ConversationUUID, PublicSessionMessageInput{
		Content: "有人加我微信说可以私下转账便宜200，靠谱吗？我想直接锁号验号",
	})
	if err != nil {
		t.Fatalf("SendPublicSessionMessage failed: %v", err)
	}
	if msgRes.AIReply == nil {
		t.Fatal("expected instant L1 AI reply while in ai mode")
	}

	// Trigger seamless AI -> Human / 3-party Escrow handoff.
	handoff, err := svc.HandoffToEscrow(ctx, HandoffToEscrowInput{
		ConversationUUID: sess.ConversationUUID,
		Reason:           "买家申请拉起3人担保群验号",
		Seller:           &PartyInput{ExternalUserID: "u_seller_99", Name: "号主老陈"},
	})
	if err != nil {
		t.Fatalf("HandoffToEscrow failed: %v", err)
	}
	if handoff.Mode != SessionModeEscrow {
		t.Fatalf("expected mode=escrow after handoff with product context, got %s", handoff.Mode)
	}
	if handoff.AssignedAgent == nil {
		t.Fatal("expected auto-assigned least-loaded agent")
	}
	if handoff.HandoffCard.ProductCode != "WZ-1088" {
		t.Fatalf("expected product_code WZ-1088, got %s", handoff.HandoffCard.ProductCode)
	}
	if len(handoff.HandoffCard.RiskFlags) == 0 {
		t.Fatal("expected risk_flags to detect off-platform 微信/私下/高客单价 signals")
	}
	if handoff.CardMessage == nil || !strings.Contains(string(handoff.CardMessage.Meta), CardTypeHandoffSummary) {
		t.Fatalf("expected yx_handoff_summary card persisted in messages")
	}
	if len(handoff.Copilot.Checklist) < 3 || len(handoff.Copilot.ReplyDrafts) < 3 {
		t.Fatalf("expected copilot checklist & reply drafts, got %+v", handoff.Copilot)
	}

	// After handoff, buyer messages should NOT trigger AI auto-reply.
	afterHandoff, err := svc.SendPublicSessionMessage(ctx, sess.ConversationUUID, PublicSessionMessageInput{
		Content: "专员你好，我已经准备好了",
	})
	if err != nil {
		t.Fatalf("SendPublicSessionMessage after handoff failed: %v", err)
	}
	if afterHandoff.AIReply != nil {
		t.Fatalf("expected no AI auto-reply after handoff to escrow mode, got %+v", afterHandoff.AIReply)
	}

	// Muting buyer should block subsequent public messages.
	if _, err := svc.MuteParticipant(ctx, sess.ConversationUUID, sess.BuyerUserID, true); err != nil {
		t.Fatalf("MuteParticipant failed: %v", err)
	}
	_, err = svc.SendPublicSessionMessage(ctx, sess.ConversationUUID, PublicSessionMessageInput{
		Content: "被禁言后发消息",
	})
	if err == nil {
		t.Fatal("expected muted buyer to be blocked from sending message")
	}
	var envErr envelope.Error
	if !errors.As(err, &envErr) || envErr.ErrorType != envelope.PermissionError {
		t.Fatalf("expected PermissionError for muted buyer, got %v", err)
	}
}

func TestHandoffSummaryUsesLLMWhenAvailableAndFallsBackOnError(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()

	goodAI := &stubAI{
		resp: `{"summary":"LLM精简摘要：买家确认下单王者典藏号","buyer_intent":"立即拍下","product_code":"WZ-1","key_questions":["是否二次实名"],"risk_flags":["高价单"],"recommended_actions":["立刻建群"]}`,
	}
	svc := NewService(store, nil, goodAI, nil)
	card := svc.SynthesizeHandoffSummary(ctx, []RoomMessage{{SenderRole: RoleBuyer, TextContent: "能买吗？"}}, &ProductContext{ProductCode: "WZ-1"}, "转人工")
	if !strings.Contains(card.Summary, "LLM精简摘要") {
		t.Fatalf("expected LLM summary to be used, got %+v", card)
	}

	brokenAI := &stubAI{err: errors.New("provider timeout")}
	svcFallback := NewService(store, nil, brokenAI, nil)
	fallbackCard := svcFallback.SynthesizeHandoffSummary(ctx, []RoomMessage{{SenderRole: RoleBuyer, TextContent: "能便宜点吗？怕找回"}}, &ProductContext{ProductCode: "WZ-2", PriceCents: 150000}, "转人工")
	if fallbackCard.Summary == "" || len(fallbackCard.RiskFlags) == 0 {
		t.Fatalf("expected deterministic fallback summary and risk flags, got %+v", fallbackCard)
	}
}

func TestCopilotPackGenerationAcrossStagesAndGames(t *testing.T) {
	for _, tc := range []struct {
		stage int
		game  string
	}{
		{StageLocked, "wzry"},
		{StageVerify, "wzry"},
		{StageVerify, "ys"},
		{StageVerify, "hpjy"},
		{StageVerify, "lol"},
		{StageRebind, "wzry"},
		{StageContract, "wzry"},
		{StagePayout, "wzry"},
		{StageCanceled, "wzry"},
	} {
		pack := BuildCopilotPack(tc.stage, tc.game, "CODE-1", "ORD-1", 120000, json.RawMessage(`{"note":"二次实名"}`))
		if pack.Stage != tc.stage || pack.StageLabel != StageLabel(tc.stage) {
			t.Fatalf("stage mismatch for %+v: got %+v", tc, pack)
		}
		if len(pack.Checklist) == 0 {
			t.Fatalf("expected non-empty checklist for stage %d game %s", tc.stage, tc.game)
		}
		if len(pack.ReplyDrafts) < 3 {
			t.Fatalf("expected at least 3 reply drafts for stage %d, got %d", tc.stage, len(pack.ReplyDrafts))
		}
		if len(pack.RiskTips) < 2 {
			t.Fatalf("expected high-value + 二次 risk tips, got %+v", pack.RiskTips)
		}
	}
}

func TestStaffVerificationAndAlerts(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	svc := NewService(store, nil, nil, nil)

	activeTrue := true
	activeFalse := false
	_, _ = svc.UpsertStaffIdentity(ctx, UpsertStaffInput{
		UserID: 10, StaffCode: "YX-8801", QQNumber: "1008801", WXID: "yx_wx_8801", DisplayName: "官方专员小林", IsActive: &activeTrue,
	})
	_, _ = svc.UpsertStaffIdentity(ctx, UpsertStaffInput{
		UserID: 11, StaffCode: "YX-8802", QQNumber: "1008802", WXID: "yx_wx_8802", DisplayName: "离职客服小张", IsActive: &activeFalse,
	})

	// Case-insensitive staff code verification.
	v1, err := svc.VerifyStaffIdentity(ctx, "yx-8801", "", "")
	if err != nil || !v1.Verified || !v1.IsActive || v1.StaffCode != "YX-8801" {
		t.Fatalf("expected active staff verified, got %+v err=%v", v1, err)
	}
	// QQ lookup.
	vQQ, err := svc.VerifyStaffIdentity(ctx, "", "1008801", "")
	if err != nil || !vQQ.Verified || vQQ.DisplayName != "官方专员小林" {
		t.Fatalf("expected QQ lookup verified, got %+v err=%v", vQQ, err)
	}
	// Inactive staff must return verified=false with fraud warning.
	vInactive, err := svc.VerifyStaffIdentity(ctx, "YX-8802", "", "")
	if err != nil || vInactive.Verified || vInactive.IsActive || !strings.Contains(vInactive.WarningTip, "停用") {
		t.Fatalf("expected inactive staff warning, got %+v err=%v", vInactive, err)
	}
	// Unknown staff must return verified=false with impersonation warning.
	vFake, err := svc.VerifyStaffIdentity(ctx, "YX-9999", "", "")
	if err != nil || vFake.Verified || !strings.Contains(vFake.WarningTip, "假冒") {
		t.Fatalf("expected unknown staff fraud warning, got %+v err=%v", vFake, err)
	}
	// Empty query returns InputError.
	if _, err := svc.VerifyStaffIdentity(ctx, "", "", ""); err == nil {
		t.Fatal("expected InputError when all staff query params are empty")
	}

	// Timeout alerts: seed one stuck room (45m ago, stage 2) and one completed room (60m ago, stage 5).
	c1, _ := store.CreateConversation(ctx, 100, 1, 1, nil, "stuck", nil)
	c2, _ := store.CreateConversation(ctx, 100, 1, 1, nil, "done", nil)
	_, _ = store.UpsertEscrowRoom(ctx, EscrowRoom{
		ConversationID: c1.ID, ConversationUUID: c1.UUID, OrderNo: "ORD-STUCK", GameAlias: "wzry",
		ProductCode: "WZ-S", EscrowStage: StageVerify, UpdatedAt: time.Now().UTC().Add(-45 * time.Minute),
	})
	_, _ = store.UpsertEscrowRoom(ctx, EscrowRoom{
		ConversationID: c2.ID, ConversationUUID: c2.UUID, OrderNo: "ORD-DONE", GameAlias: "wzry",
		ProductCode: "WZ-D", EscrowStage: StagePayout, UpdatedAt: time.Now().UTC().Add(-60 * time.Minute),
	})

	alerts, err := svc.ListTimeoutAlerts(ctx, 30)
	if err != nil {
		t.Fatalf("ListTimeoutAlerts failed: %v", err)
	}
	if len(alerts) != 1 || alerts[0].OrderNo != "ORD-STUCK" {
		t.Fatalf("expected exactly 1 timeout alert for ORD-STUCK, got %+v", alerts)
	}
}

func TestHumanHandoffKeepsProductWithoutSeller(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	lo := logf.New(logf.Opts{})
	svc := NewService(store, ws.NewHub(&lo, nil), nil, &lo)
	sess, err := svc.EnsurePublicSupportSession(ctx, PublicSessionInput{
		BuyerExternalID: "buyer-human",
		BuyerName:       "售前买家",
		ContextLink:     &ProductContext{ProductID: 1088, ProductCode: "WZ-1088", Title: "售前商品", GameAlias: "wzry", PriceCents: 168000},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := HandoffToEscrowInput{
		ConversationUUID: sess.ConversationUUID,
		TargetMode:       SessionModeHuman,
		Seller:           &PartyInput{ExternalUserID: "seller-human", Name: "卖家"},
		OrderNo:          "test-order",
	}
	h, err := svc.HandoffToEscrow(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if h.Mode != SessionModeHuman || h.Room != nil || h.AssignedAgent == nil || h.HandoffCard.ProductCode != "WZ-1088" {
		t.Fatalf("unexpected handoff: %+v", h)
	}
	for _, p := range h.Participants {
		if p.Role == RoleSeller {
			t.Fatal("seller joined a private conversation")
		}
	}
	res, err := svc.SendPublicSessionMessage(ctx, sess.ConversationUUID, PublicSessionMessageInput{
		Content: "请问还在售吗", SenderRole: RoleAgent, SenderExternalID: "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	res.Message.ExtractSenderRole()
	if res.Mode != SessionModeHuman || res.AIReply != nil || res.Message.SenderRole != RoleBuyer {
		t.Fatalf("unexpected buyer message after handoff: %+v", res)
	}
	in.TargetMode = SessionModeEscrow
	if group, err := svc.HandoffToEscrow(ctx, in); err != nil || group.Room == nil || group.Mode != SessionModeEscrow {
		t.Fatalf("upgrade failed: %+v, %v", group, err)
	}
	in.TargetMode = SessionModeHuman
	if _, err := svc.HandoffToEscrow(ctx, in); err == nil {
		t.Fatal("a group cannot become a private conversation")
	}
}

func TestCheckoutReusesPrivateInquiry(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	lo := logf.New(logf.Opts{})
	svc := NewService(store, ws.NewHub(&lo, nil), nil, &lo)
	sess, err := svc.EnsurePublicSupportSession(ctx, PublicSessionInput{
		BuyerExternalID: "checkout-buyer", BuyerName: "买家",
		ContextLink: &ProductContext{ProductID: 3, ProductCode: "P3", GameAlias: "wzry", PriceCents: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := svc.HandoffToEscrow(ctx, HandoffToEscrowInput{ConversationUUID: sess.ConversationUUID, TargetMode: SessionModeHuman})
	if err != nil {
		t.Fatal(err)
	}
	in := CreateEscrowRoomInput{
		ConversationUUID: sess.ConversationUUID, OrderNo: "O3", ProductID: 3, ProductCode: "P3", GameAlias: "wzry", PriceCents: 100,
		Buyer: PartyInput{ExternalUserID: "other"}, Seller: PartyInput{ExternalUserID: "checkout-seller"},
	}
	if _, err := svc.CreateEscrowRoom(ctx, in); err == nil {
		t.Fatal("accepted a different buyer")
	}
	in.Buyer.ExternalUserID = "checkout-buyer"
	room, err := svc.CreateEscrowRoom(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if room.ConversationUUID != sess.ConversationUUID || room.AssignedUserID == nil || *room.AssignedUserID != h.AssignedAgent.ID ||
		room.OrderCardMessage == nil || len(room.Participants) != 3 {
		t.Fatalf("lost session, agent or order card: %+v", room)
	}
	in.OrderNo = "unrelated"
	if _, err := svc.CreateEscrowRoom(ctx, in); err == nil {
		t.Fatal("overwrote the previous order")
	}
}

func TestSubmitPublicEvaluationPersistsAndBroadcasts(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	lo := logf.New(logf.Opts{})
	hub := ws.NewHub(&lo, nil)
	svc := NewService(store, hub, nil, &lo)

	_, _ = svc.UpsertStaffIdentity(ctx, UpsertStaffInput{
		UserID:      10,
		StaffCode:   "YX-8801",
		DisplayName: "游选小川",
	})

	detail, err := svc.CreateEscrowRoom(ctx, CreateEscrowRoomInput{
		OrderNo:     "ORD-EVAL-01",
		GameAlias:   "val",
		ProductID:   501,
		ProductCode: "VAL-501",
		Title:       "无畏契约全套皮肤号",
		PriceCents:  99900,
		Buyer:       PartyInput{ExternalUserID: "buyer_eval_1", Name: "买家小李"},
		Seller:      PartyInput{ExternalUserID: "seller_eval_1", Name: "卖家老张"},
		AgentID:     10,
	})
	if err != nil {
		t.Fatalf("CreateEscrowRoom failed: %v", err)
	}

	// Reject out-of-range scores.
	if _, err := svc.SubmitPublicEvaluation(ctx, detail.ConversationUUID, PublicEvaluateInput{Score: 0}); err == nil {
		t.Fatal("expected error for score=0")
	}
	if _, err := svc.SubmitPublicEvaluation(ctx, detail.ConversationUUID, PublicEvaluateInput{Score: 6}); err == nil {
		t.Fatal("expected error for score=6")
	}

	pubClient := &ws.Client{ID: 0, Hub: hub, Send: make(chan wsmodels.WSMessage, 8)}
	hub.SubscribePublicRoom(pubClient, detail.ConversationUUID)

	evalRes, err := svc.SubmitPublicEvaluation(ctx, detail.ConversationUUID, PublicEvaluateInput{
		Score:   5,
		Comment: "验号换绑非常快，专业放心",
	})
	if err != nil {
		t.Fatalf("SubmitPublicEvaluation failed: %v", err)
	}
	if !evalRes.Evaluation.Submitted || evalRes.Evaluation.Score != 5 || evalRes.Evaluation.StaffCode != "YX-8801" {
		t.Fatalf("unexpected eval result: %+v", evalRes.Evaluation)
	}
	if evalRes.CardMessage == nil || !strings.Contains(string(evalRes.CardMessage.Meta), `"submitted":true`) {
		t.Fatalf("expected persisted eval card message with submitted=true, got %+v", evalRes.CardMessage)
	}
	if len(pubClient.Send) != 1 {
		t.Fatalf("expected public WS subscriber to receive eval card broadcast, got %d", len(pubClient.Send))
	}

	// Reload public session and verify persisted evaluation is returned.
	reloaded, err := svc.GetPublicSupportSession(ctx, detail.ConversationUUID)
	if err != nil {
		t.Fatalf("GetPublicSupportSession failed: %v", err)
	}
	if reloaded.Evaluation == nil || reloaded.Evaluation.Score != 5 || reloaded.Evaluation.Comment != "验号换绑非常快，专业放心" {
		t.Fatalf("expected persisted evaluation on reload, got %+v", reloaded.Evaluation)
	}
}

func TestAllGameAliasesAndArbitraryAliasHandling(t *testing.T) {
	expected := map[string]string{
		"wzry":        "王者荣耀",
		"hpjy":        "和平精英",
		"ys":          "原神",
		"lol":         "英雄联盟",
		"val":         "无畏契约",
		"mc":          "鸣潮",
		"sr":          "崩坏：星穹铁道",
		"zzz":         "绝区零",
		"cfm":         "穿越火线：枪战王者",
		"yj":          "永劫无间",
		"hyrz":        "火影忍者",
		"sjz":         "三角洲行动",
		"custom_game": "custom_game",
		"":            "游戏账号",
	}
	for alias, want := range expected {
		if got := gameDisplayName(alias); got != want {
			t.Fatalf("gameDisplayName(%q) = %q, want %q", alias, got, want)
		}
		pack := BuildCopilotPack(StageVerify, alias, "CODE-1", "ORD-1", 50000, nil)
		if len(pack.Checklist) < 3 {
			t.Fatalf("BuildCopilotPack(%q) returned fewer than 3 checklist items", alias)
		}
	}

	longAlias := strings.Repeat("a", 50)
	if got := normalizeGameAlias(longAlias); len([]rune(got)) != 32 {
		t.Fatalf("expected normalizeGameAlias to cap at 32 runes, got %d", len([]rune(got)))
	}
}
