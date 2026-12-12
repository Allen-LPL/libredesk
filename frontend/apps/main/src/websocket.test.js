// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { WebSocketClient } from './websocket'
import { WS_EVENT } from '@main/constants/websocket'

const { conversationStore, connectionStore, escrowStore } = vi.hoisted(() => ({
  conversationStore: {
    conversations: { data: [{ uuid: 'conversation-a' }] },
    conversation: { data: { uuid: 'conversation-a' } },
    refreshMessagesAfterReconnect: vi.fn(),
    pushEscrowMessage: vi.fn()
  },
  connectionStore: { setConnecting: vi.fn(), setConnectionFailed: vi.fn() },
  escrowStore: {
    applyCardEvent: vi.fn(),
    applyStageUpdatedEvent: vi.fn(),
    applyParticipantChangedEvent: vi.fn(),
    applyHandoffEvent: vi.fn()
  }
}))

vi.mock('@main/stores/conversation', () => ({ useConversationStore: () => conversationStore }))
vi.mock('@main/stores/connection', () => ({ useConnectionStore: () => connectionStore }))
vi.mock('@main/stores/escrow', () => ({ useEscrowStore: () => escrowStore }))
vi.mock('@main/stores/notification', () => ({ useNotificationStore: () => ({}) }))
vi.mock('@main/stores/users', () => ({ useUsersStore: () => ({}) }))
vi.mock('@main/stores/user', () => ({ useUserStore: () => ({}) }))
vi.mock('@shared-ui/composables/useNotificationSound', () => ({ playNotificationSound: vi.fn() }))

let sockets
let listeners

class FakeSocket {
  static CONNECTING = 0
  static OPEN = 1

  constructor () {
    this.readyState = FakeSocket.CONNECTING
    this.listeners = {}
    this.sent = []
    this.closed = false
    sockets.push(this)
  }

  addEventListener (type, handler) { this.listeners[type] = handler }
  send (payload) { this.sent.push(JSON.parse(payload)) }
  close () { this.closed = true }
  emit (type) {
    if (type === 'open') this.readyState = FakeSocket.OPEN
    this.listeners[type]({ target: this })
  }
}

beforeEach(() => {
  sockets = []
  listeners = {}
  vi.clearAllMocks()
  vi.useFakeTimers()
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.spyOn(window, 'addEventListener').mockImplementation((type, listener) => { listeners[type] = listener })
})

afterEach(() => {
  vi.clearAllTimers()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('websocket reconnect timers', () => {
  it('restores subscriptions and history when focus arrives during the retry delay', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnect()
    listeners.focus()
    vi.advanceTimersByTime(1000)
    const current = sockets[1]
    current.emit('open')

    expect(current.sent).toEqual([
      { type: WS_EVENT.LIST_SUBSCRIBE_REPLACE, data: { uuids: ['conversation-a'] } },
      { type: WS_EVENT.CONVERSATION_SUBSCRIBE, data: { conversation_uuid: 'conversation-a' } }
    ])
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('lets focus restart retries after reaching the attempt limit', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnectAttempts = client.maxReconnectAttempts
    client.reconnect()
    expect(connectionStore.setConnectionFailed).toHaveBeenLastCalledWith(true)

    listeners.focus()
    vi.advanceTimersByTime(1000)
    sockets[1].emit('open')

    expect(sockets).toHaveLength(2)
    expect(connectionStore.setConnectionFailed).toHaveBeenLastCalledWith(false)
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('keeps a successful connection and its subscriptions after focus schedules another retry', () => {
    const client = new WebSocketClient()
    client.init()
    client.reconnect()
    vi.advanceTimersByTime(1000)
    const current = sockets[1]
    listeners.focus()
    current.emit('open')
    vi.advanceTimersByTime(1000)

    expect(sockets).toHaveLength(2)
    expect(client.socket).toBe(current)
    expect(current.closed).toBe(false)
    expect(client.reconnectTimer).toBeNull()
    expect(current.sent).toEqual([
      { type: WS_EVENT.LIST_SUBSCRIBE_REPLACE, data: { uuids: ['conversation-a'] } },
      { type: WS_EVENT.CONVERSATION_SUBSCRIBE, data: { conversation_uuid: 'conversation-a' } }
    ])
    expect(conversationStore.refreshMessagesAfterReconnect).toHaveBeenCalledOnce()
  })

  it('keeps the current retry when a superseded socket opens', () => {
    const client = new WebSocketClient()
    client.init()
    const superseded = sockets[0]
    client.reconnect()
    vi.advanceTimersByTime(1000)
    listeners.focus()
    const timer = client.reconnectTimer
    superseded.emit('open')

    expect(client.reconnectTimer).toBe(timer)
    expect(conversationStore.refreshMessagesAfterReconnect).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1000)
    expect(sockets).toHaveLength(3)
  })
})

describe('escrow realtime websocket events', () => {
  it('updates escrow store and pushes card messages on escrow_card and escrow:stage_updated', () => {
    const client = new WebSocketClient()
    client.init()
    const socket = sockets[0]
    socket.emit('open')

    socket.listeners.message({
      target: socket,
      data: JSON.stringify({
        type: WS_EVENT.ESCROW_CARD,
        conversation_uuid: 'conversation-a',
        data: {
          card_type: 'yx_order_card',
          message: { uuid: 'msg-card-1', content: '[担保订单卡]' }
        }
      })
    })

    expect(escrowStore.applyCardEvent).toHaveBeenCalledWith('conversation-a', {
      card_type: 'yx_order_card',
      message: { uuid: 'msg-card-1', content: '[担保订单卡]' }
    })
    expect(conversationStore.pushEscrowMessage).toHaveBeenCalledWith('conversation-a', {
      uuid: 'msg-card-1',
      content: '[担保订单卡]'
    })

    socket.listeners.message({
      target: socket,
      data: JSON.stringify({
        type: WS_EVENT.ESCROW_STAGE_UPDATED_COLON,
        conversation_uuid: 'conversation-a',
        data: {
          stage: 3,
          stage_label: '换绑',
          audit_message: { uuid: 'msg-audit-1', content: '进入换绑阶段' }
        }
      })
    })

    expect(escrowStore.applyStageUpdatedEvent).toHaveBeenCalledWith('conversation-a', {
      stage: 3,
      stage_label: '换绑',
      audit_message: { uuid: 'msg-audit-1', content: '进入换绑阶段' }
    })
    expect(conversationStore.pushEscrowMessage).toHaveBeenCalledWith('conversation-a', {
      uuid: 'msg-audit-1',
      content: '进入换绑阶段'
    })

    socket.listeners.message({
      target: socket,
      data: JSON.stringify({
        type: WS_EVENT.ESCROW_PARTICIPANT_CHANGED_COLON,
        conversation_uuid: 'conversation-a',
        data: { action: 'joined', participants: [{ user_id: 9, role: 'seller' }] }
      })
    })

    expect(escrowStore.applyParticipantChangedEvent).toHaveBeenCalledWith('conversation-a', {
      action: 'joined',
      participants: [{ user_id: 9, role: 'seller' }]
    })
  })
})
