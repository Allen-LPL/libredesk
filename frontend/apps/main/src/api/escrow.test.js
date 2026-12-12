import { beforeEach, describe, expect, it, vi } from 'vitest'

const httpMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

vi.mock('@main/api/index.js', () => ({
  http: httpMock,
  AI_TIMEOUT: 120000
}))

import escrowApi from './escrow'

beforeEach(() => {
  vi.clearAllMocks()
})

describe('main escrow API client', () => {
  it('calls GET /api/v1/conversations/{uuid}/escrow', async () => {
    httpMock.get.mockResolvedValue({ data: { data: {} } })
    await escrowApi.getEscrowRoom('conv-123')
    expect(httpMock.get).toHaveBeenCalledWith('/api/v1/conversations/conv-123/escrow')
  })

  it('calls PUT /api/v1/conversations/{uuid}/escrow/stage', async () => {
    httpMock.put.mockResolvedValue({ data: { data: {} } })
    await escrowApi.advanceEscrowStage('conv-123', { stage: 2, note: '开始验号' })
    expect(httpMock.put).toHaveBeenCalledWith('/api/v1/conversations/conv-123/escrow/stage', {
      stage: 2,
      note: '开始验号'
    })
  })

  it('calls POST /api/v1/conversations/{uuid}/escrow/cards', async () => {
    httpMock.post.mockResolvedValue({ data: { data: {} } })
    const body = { card_type: 'yx_order_card', payload: { order_no: 'ORD-1' } }
    await escrowApi.sendEscrowCard('conv-123', body)
    expect(httpMock.post).toHaveBeenCalledWith('/api/v1/conversations/conv-123/escrow/cards', body)
  })

  it('calls POST /api/v1/conversations/{uuid}/handoff-escrow with AI timeout', async () => {
    httpMock.post.mockResolvedValue({ data: { data: {} } })
    await escrowApi.handoffToEscrow('conv-123', { reason: '转人工' })
    expect(httpMock.post).toHaveBeenCalledWith(
      '/api/v1/conversations/conv-123/handoff-escrow',
      { reason: '转人工' },
      { timeout: 120000 }
    )
  })

  it('manages participants via POST, PUT mute, DELETE, and PUT transfer', async () => {
    httpMock.post.mockResolvedValue({ data: { data: {} } })
    httpMock.put.mockResolvedValue({ data: { data: {} } })
    httpMock.delete.mockResolvedValue({ data: { data: true } })

    await escrowApi.addEscrowParticipant('conv-123', { name: '卖家A', role: 'seller' })
    expect(httpMock.post).toHaveBeenCalledWith(
      '/api/v1/conversations/conv-123/escrow/participants',
      { name: '卖家A', role: 'seller' }
    )

    await escrowApi.muteEscrowParticipant('conv-123', 42, true)
    expect(httpMock.put).toHaveBeenCalledWith(
      '/api/v1/conversations/conv-123/escrow/participants/42/mute',
      { is_muted: true }
    )

    await escrowApi.removeEscrowParticipant('conv-123', 42)
    expect(httpMock.delete).toHaveBeenCalledWith(
      '/api/v1/conversations/conv-123/escrow/participants/42'
    )

    await escrowApi.transferEscrowRoom('conv-123', { target_agent_id: 99, note: '交接班' })
    expect(httpMock.put).toHaveBeenCalledWith('/api/v1/conversations/conv-123/escrow/transfer', {
      target_agent_id: 99,
      note: '交接班'
    })
  })

  it('fetches copilot, alerts, and staff identities and upserts staff', async () => {
    httpMock.get.mockResolvedValue({ data: { data: [] } })
    httpMock.post.mockResolvedValue({ data: { data: {} } })

    await escrowApi.getEscrowCopilot('conv-123')
    expect(httpMock.get).toHaveBeenCalledWith('/api/v1/conversations/conv-123/escrow/copilot')

    await escrowApi.getEscrowAlerts(45)
    expect(httpMock.get).toHaveBeenCalledWith('/api/v1/escrow/alerts', {
      params: { threshold_minutes: 45 }
    })

    await escrowApi.listEscrowStaff()
    expect(httpMock.get).toHaveBeenCalledWith('/api/v1/escrow/staff')

    const staff = {
      user_id: 7,
      staff_code: 'YX-8801',
      display_name: '金牌专员',
      qq_number: '10086',
      wx_id: 'yx_8801',
      is_active: true
    }
    await escrowApi.upsertEscrowStaff(staff)
    expect(httpMock.post).toHaveBeenCalledWith('/api/v1/escrow/staff', staff)
  })
})
