// Package ws handles WebSocket connections and broadcasting messages to clients.
package ws

import (
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/fasthttp/websocket"
	"github.com/zerodha/logf"
)

// agentOfflineGrace is how long an agent can have no open socket before being marked offline, so page reloads don't flip their status.
const agentOfflineGrace = 30 * time.Second

// Hub maintains the set of registered websockets clients.
type Hub struct {
	lo *logf.Logger

	clients      map[int][]*Client
	clientsMutex sync.RWMutex

	offlineGrace time.Duration
	closing      atomic.Bool

	convSubsList   map[string]map[*Client]struct{}
	convSubsOpen   map[string]map[*Client]struct{}
	publicSubs     map[string]map[*Client]struct{}
	clientListSubs map[*Client]map[string]struct{}
	clientOpenSub  map[*Client]string
	clientPubSub   map[*Client]string
	subsMu         sync.RWMutex

	userStore         userStore
	conversationStore conversationStore
}

type userStore interface {
	UpdateLastActive(userID int) (bool, error)
	MarkAgentOffline(userID int) bool
}

type conversationStore interface {
	BroadcastTypingToWidgetClientsOnly(conversationUUID string, isTyping bool)
	FilterAuthorizedListUUIDs(agentID int, uuids []string) ([]string, error)
	BroadcastAgentAvailability(agentID int, status string)
}

// NewHub creates a new websocket hub.
func NewHub(lo *logf.Logger, userStore userStore) *Hub {
	return &Hub{
		lo:                lo,
		clients:           make(map[int][]*Client, 64),
		clientsMutex:      sync.RWMutex{},
		offlineGrace:      agentOfflineGrace,
		convSubsList:      make(map[string]map[*Client]struct{}, 1024),
		convSubsOpen:      make(map[string]map[*Client]struct{}, 64),
		publicSubs:        make(map[string]map[*Client]struct{}, 64),
		clientListSubs:    make(map[*Client]map[string]struct{}, 64),
		clientOpenSub:     make(map[*Client]string, 64),
		clientPubSub:      make(map[*Client]string, 64),
		userStore:         userStore,
		conversationStore: nil,
	}
}

func (h *Hub) KickUser(userID int) {
	h.clientsMutex.RLock()
	clients := append([]*Client(nil), h.clients[userID]...)
	h.clientsMutex.RUnlock()
	if len(clients) == 0 {
		return
	}
	h.lo.Debug("kicking user ws connections", "user_id", userID, "connections", len(clients))
	closeClients(clients, websocket.CloseNormalClosure, "kicked")
}

// CloseAll sends a close frame to every connected client and returns the number closed.
func (h *Hub) CloseAll() int {
	h.closing.Store(true)
	h.clientsMutex.RLock()
	clients := make([]*Client, 0, len(h.clients))
	for _, userClients := range h.clients {
		clients = append(clients, userClients...)
	}
	h.clientsMutex.RUnlock()

	h.subsMu.RLock()
	for c := range h.clientPubSub {
		clients = append(clients, c)
	}
	h.subsMu.RUnlock()

	closeClients(clients, websocket.CloseGoingAway, "server shutting down")
	return len(clients)
}

// SubscribePublicRoom registers a public escrow session WebSocket client for a single conversation.
// Public subscribers are isolated from agent client maps and only receive room-scoped broadcasts.
func (h *Hub) SubscribePublicRoom(client *Client, uuid string) {
	if client == nil || uuid == "" {
		return
	}
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	if prev, ok := h.clientPubSub[client]; ok && prev != uuid {
		delete(h.publicSubs[prev], client)
		if len(h.publicSubs[prev]) == 0 {
			delete(h.publicSubs, prev)
		}
	}
	h.clientPubSub[client] = uuid
	if h.publicSubs[uuid] == nil {
		h.publicSubs[uuid] = make(map[*Client]struct{})
	}
	h.publicSubs[uuid][client] = struct{}{}
}

// UnsubscribePublicRoom removes a public escrow session WebSocket client from its conversation subscription.
func (h *Hub) UnsubscribePublicRoom(client *Client) {
	if client == nil {
		return
	}
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	if prev, ok := h.clientPubSub[client]; ok {
		delete(h.publicSubs[prev], client)
		if len(h.publicSubs[prev]) == 0 {
			delete(h.publicSubs, prev)
		}
		delete(h.clientPubSub, client)
	}
}

// ListPublicRoomSubscribers returns all active public escrow session WS clients for a conversation.
func (h *Hub) ListPublicRoomSubscribers(uuid string) []*Client {
	h.subsMu.RLock()
	defer h.subsMu.RUnlock()
	pubSet := h.publicSubs[uuid]
	if len(pubSet) == 0 {
		return nil
	}
	out := make([]*Client, 0, len(pubSet))
	for c := range pubSet {
		out = append(out, c)
	}
	return out
}

// BroadcastToPublicRoom sends a structured room event only to public session WS subscribers for conversationUUID.
func (h *Hub) BroadcastToPublicRoom(conversationUUID string, event models.Event) int {
	if conversationUUID == "" {
		return 0
	}
	if event.ConversationUUID == "" {
		event.ConversationUUID = conversationUUID
	}
	clients := h.ListPublicRoomSubscribers(conversationUUID)
	if len(clients) == 0 {
		return 0
	}
	payload, err := json.Marshal(event)
	if err != nil {
		if h.lo != nil {
			h.lo.Error("error marshalling public room WS event", "type", event.Type, "conversation_uuid", conversationUUID, "error", err)
		}
		return 0
	}
	for _, c := range clients {
		c.SendMessage(payload, websocket.TextMessage)
	}
	return len(clients)
}

// SubscribeListReplace replaces list-source subs; open-source subs are untouched so deep links survive list refreshes.
func (h *Hub) SubscribeListReplace(client *Client, uuids []string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for uuid := range h.clientListSubs[client] {
		delete(h.convSubsList[uuid], client)
		if len(h.convSubsList[uuid]) == 0 {
			delete(h.convSubsList, uuid)
		}
	}
	h.clientListSubs[client] = make(map[string]struct{}, len(uuids))
	for _, uuid := range uuids {
		h.clientListSubs[client][uuid] = struct{}{}
		if h.convSubsList[uuid] == nil {
			h.convSubsList[uuid] = make(map[*Client]struct{})
		}
		h.convSubsList[uuid][client] = struct{}{}
	}
}

// SubscribeOpenConv sets the client's single open-conversation sub, replacing any previous one.
func (h *Hub) SubscribeOpenConv(client *Client, uuid string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	if prev, ok := h.clientOpenSub[client]; ok && prev != uuid {
		delete(h.convSubsOpen[prev], client)
		if len(h.convSubsOpen[prev]) == 0 {
			delete(h.convSubsOpen, prev)
		}
	}
	h.clientOpenSub[client] = uuid
	if h.convSubsOpen[uuid] == nil {
		h.convSubsOpen[uuid] = make(map[*Client]struct{})
	}
	h.convSubsOpen[uuid][client] = struct{}{}
}

// ListSubscribers returns the union of list-source and open-source subscribers for a conversation.
func (h *Hub) ListSubscribers(uuid string) []*Client {
	h.subsMu.RLock()
	defer h.subsMu.RUnlock()
	listSet := h.convSubsList[uuid]
	openSet := h.convSubsOpen[uuid]
	if len(listSet) == 0 && len(openSet) == 0 {
		return nil
	}
	union := make(map[*Client]struct{}, len(listSet)+len(openSet))
	for c := range listSet {
		union[c] = struct{}{}
	}
	for c := range openSet {
		union[c] = struct{}{}
	}
	out := make([]*Client, 0, len(union))
	for c := range union {
		out = append(out, c)
	}
	return out
}

// RetainSubscribers drops the conversation's subscribers whose agent is not in allowedAgentIDs.
func (h *Hub) RetainSubscribers(uuid string, allowedAgentIDs []int) {
	for _, c := range h.ListSubscribers(uuid) {
		if !slices.Contains(allowedAgentIDs, c.ID) {
			h.removeConversationSub(c, uuid)
		}
	}
}

// ClearClientSubs drops all of a client's list and open subscriptions.
func (h *Hub) ClearClientSubs(client *Client) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for uuid := range h.clientListSubs[client] {
		delete(h.convSubsList[uuid], client)
		if len(h.convSubsList[uuid]) == 0 {
			delete(h.convSubsList, uuid)
		}
	}
	delete(h.clientListSubs, client)
	if prev, ok := h.clientOpenSub[client]; ok {
		delete(h.convSubsOpen[prev], client)
		if len(h.convSubsOpen[prev]) == 0 {
			delete(h.convSubsOpen, prev)
		}
		delete(h.clientOpenSub, client)
	}
	if prev, ok := h.clientPubSub[client]; ok {
		delete(h.publicSubs[prev], client)
		if len(h.publicSubs[prev]) == 0 {
			delete(h.publicSubs, prev)
		}
		delete(h.clientPubSub, client)
	}
}

// SetConversationStore sets the conversation store for cross-broadcasting.
func (h *Hub) SetConversationStore(manager conversationStore) {
	h.conversationStore = manager
}

// AddClient adds a new client to the hub.
func (h *Hub) AddClient(client *Client) {
	h.clientsMutex.Lock()
	defer h.clientsMutex.Unlock()
	h.clients[client.ID] = append(h.clients[client.ID], client)
}

// RemoveClient removes a client from the hub.
func (h *Hub) RemoveClient(client *Client) {
	h.clientsMutex.Lock()
	defer h.clientsMutex.Unlock()

	if clients, ok := h.clients[client.ID]; ok {
		if i := slices.Index(clients, client); i >= 0 {
			clients = slices.Delete(clients, i, i+1)
		}
		if len(clients) == 0 {
			delete(h.clients, client.ID)
			if h.userStore != nil && !h.closing.Load() {
				time.AfterFunc(h.offlineGrace, func() { h.markOfflineIfDisconnected(client.ID) })
			}
		} else {
			h.clients[client.ID] = clients
		}
	}
	h.ClearClientSubs(client)
}

func (h *Hub) ConnectedUserIDs() []int {
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()
	out := make([]int, 0, len(h.clients))
	for id, clients := range h.clients {
		if len(clients) > 0 {
			out = append(out, id)
		}
	}
	return out
}

// PushToClients sends a raw payload directly to the given client connections.
func (h *Hub) PushToClients(clients []*Client, data []byte) {
	for _, c := range clients {
		c.SendMessage(data, websocket.TextMessage)
	}
}

// BroadcastMessage broadcasts a message to the specified users.
// If no users are specified, the message is broadcast to all users.
func (h *Hub) BroadcastMessage(msg models.BroadcastMessage) {
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()

	// Broadcast to all users if no users are specified.
	if len(msg.Users) == 0 {
		for _, clients := range h.clients {
			for _, client := range clients {
				client.SendMessage(msg.Data, websocket.TextMessage)
			}
		}
		return
	}

	// Broadcast to specified users.
	for _, userID := range msg.Users {
		for _, client := range h.clients[userID] {
			client.SendMessage(msg.Data, websocket.TextMessage)
		}
	}
}

// BroadcastToParticipants fans out a structured room event to all active WebSocket
// clients belonging to the given participant user IDs (deduplicated). Unlike
// BroadcastMessage, an empty userIDs slice is a safe no-op.
func (h *Hub) BroadcastToParticipants(userIDs []int, event models.Event) int {
	if len(userIDs) == 0 {
		return 0
	}
	payload, err := json.Marshal(event)
	if err != nil {
		if h.lo != nil {
			h.lo.Error("error marshalling participant WS event", "type", event.Type, "error", err)
		}
		return 0
	}

	seenUsers := make(map[int]struct{}, len(userIDs))
	targets := make([]*Client, 0, len(userIDs))

	h.clientsMutex.RLock()
	for _, userID := range userIDs {
		if userID <= 0 {
			continue
		}
		if _, dup := seenUsers[userID]; dup {
			continue
		}
		seenUsers[userID] = struct{}{}
		targets = append(targets, h.clients[userID]...)
	}
	h.clientsMutex.RUnlock()

	for _, c := range targets {
		c.SendMessage(payload, websocket.TextMessage)
	}
	return len(targets)
}

// BroadcastToRoom fans out a structured room event to the union of active
// conversation subscribers and explicit participant user IDs without sending
// duplicate frames to a client present in both sets.
func (h *Hub) BroadcastToRoom(conversationUUID string, participantUserIDs []int, event models.Event) int {
	if event.ConversationUUID == "" {
		event.ConversationUUID = conversationUUID
	}
	payload, err := json.Marshal(event)
	if err != nil {
		if h.lo != nil {
			h.lo.Error("error marshalling room WS event", "type", event.Type, "conversation_uuid", conversationUUID, "error", err)
		}
		return 0
	}

	seen := make(map[*Client]struct{}, len(participantUserIDs)+4)
	if conversationUUID != "" {
		for _, c := range h.ListSubscribers(conversationUUID) {
			seen[c] = struct{}{}
		}
		for _, c := range h.ListPublicRoomSubscribers(conversationUUID) {
			seen[c] = struct{}{}
		}
	}

	if len(participantUserIDs) > 0 {
		h.clientsMutex.RLock()
		for _, userID := range participantUserIDs {
			if userID <= 0 {
				continue
			}
			for _, c := range h.clients[userID] {
				seen[c] = struct{}{}
			}
		}
		h.clientsMutex.RUnlock()
	}

	if len(seen) == 0 {
		return 0
	}

	for c := range seen {
		c.SendMessage(payload, websocket.TextMessage)
	}
	return len(seen)
}

// ParticipantOnlineStatus reports which user IDs currently have at least one active WS connection.
func (h *Hub) ParticipantOnlineStatus(userIDs []int) map[int]bool {
	status := make(map[int]bool, len(userIDs))
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()
	for _, id := range userIDs {
		status[id] = len(h.clients[id]) > 0
	}
	return status
}

func (h *Hub) BroadcastTypingToConversation(conversationUUID string, typingMsg models.TypingMessage) {
	if h.conversationStore != nil && !typingMsg.IsPrivateMessage {
		h.conversationStore.BroadcastTypingToWidgetClientsOnly(conversationUUID, typingMsg.IsTyping)
	}
}

func (h *Hub) BroadcastTypingToAllConversationClients(conversationUUID string, data []byte) {
	for _, c := range h.ListSubscribers(conversationUUID) {
		c.SendMessage(data, websocket.TextMessage)
	}
}

func (h *Hub) removeConversationSub(client *Client, uuid string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	delete(h.convSubsList[uuid], client)
	if len(h.convSubsList[uuid]) == 0 {
		delete(h.convSubsList, uuid)
	}
	delete(h.clientListSubs[client], uuid)
	delete(h.convSubsOpen[uuid], client)
	if len(h.convSubsOpen[uuid]) == 0 {
		delete(h.convSubsOpen, uuid)
	}
	if h.clientOpenSub[client] == uuid {
		delete(h.clientOpenSub, client)
	}
}

// markOfflineIfDisconnected marks the agent offline unless they reconnected during the grace period or the server is shutting down.
func (h *Hub) markOfflineIfDisconnected(userID int) {
	h.clientsMutex.RLock()
	connected := len(h.clients[userID]) > 0
	h.clientsMutex.RUnlock()
	if connected || h.closing.Load() {
		return
	}
	if h.userStore.MarkAgentOffline(userID) {
		h.broadcastAgentAvailability(userID, umodels.Offline)
	}
}

func (h *Hub) broadcastAgentAvailability(userID int, status string) {
	if h.conversationStore != nil {
		h.conversationStore.BroadcastAgentAvailability(userID, status)
	}
}

func closeClients(clients []*Client, closeCode int, reason string) {
	closeMsg := websocket.FormatCloseMessage(closeCode, reason)
	deadline := time.Now().Add(closeFrameWait)
	for _, c := range clients {
		_ = c.Conn.WriteControl(websocket.CloseMessage, closeMsg, deadline)
		_ = c.Conn.SetReadDeadline(time.Now())
		_ = c.Conn.Close()
		c.Hub.RemoveClient(c)
		c.close()
	}
}
