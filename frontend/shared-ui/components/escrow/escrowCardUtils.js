export const ESCROW_CARD_TYPES = {
  HANDOFF_SUMMARY: 'yx_handoff_summary',
  ORDER: 'yx_order_card',
  PRODUCT: 'yx_product_card',
  CONTRACT: 'yx_contract_card',
  EVAL: 'yx_eval_card'
}

export const ESCROW_STAGES = [
  { stage: 1, label: '锁号', key: 'locked' },
  { stage: 2, label: '验号', key: 'verify' },
  { stage: 3, label: '换绑', key: 'rebind' },
  { stage: 4, label: '签约', key: 'contract' },
  { stage: 5, label: '放款', key: 'payout' }
]

export const ESCROW_STAGE_CANCELED = 9

export const PARTICIPANT_ROLES = {
  buyer: { label: '买家', tone: 'primary' },
  seller: { label: '卖家', tone: 'gold' },
  agent: { label: '交易专员', tone: 'ok' },
  supervisor: { label: '主管监管', tone: 'warn' },
  ai_bot: { label: 'AI 助理', tone: 'neutral' }
}

export function getEscrowStageLabel(stage) {
  const num = Number(stage)
  if (num === ESCROW_STAGE_CANCELED) return '已取消'
  const found = ESCROW_STAGES.find((item) => item.stage === num)
  return found ? found.label : '未知'
}

export function getNextEscrowStage(currentStage) {
  const num = Number(currentStage)
  if (num >= 1 && num < 5) return num + 1
  return null
}

export function canTransitionEscrowStage(from, to) {
  const fromNum = Number(from)
  const toNum = Number(to)
  if (fromNum === toNum || fromNum === 5 || fromNum === ESCROW_STAGE_CANCELED) return false
  if (fromNum >= 1 && fromNum <= 4) {
    return toNum === fromNum + 1 || toNum === ESCROW_STAGE_CANCELED
  }
  return false
}

export function formatPriceCents(priceCents) {
  const cents = Number(priceCents)
  if (!Number.isFinite(cents)) return '¥0.00'
  const yuan = cents / 100
  return `¥${yuan.toLocaleString('zh-CN', {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2
  })}`
}

/**
 * Sign-aware market deviation formatter aligned with DESIGN.md v4.0.
 * valuePct > 0 => 高于均价 +X%
 * valuePct < 0 => 低于均价 X%
 * valuePct === 0 => 持平同配均价
 */
export function formatMarketDeviation(valuePct) {
  if (valuePct === null || valuePct === undefined || valuePct === '') return null
  const num = Number(valuePct)
  if (!Number.isFinite(num)) return null
  const v = Math.round(num)
  if (v > 0) {
    return { label: `高于均价 +${v}%`, tone: 'warn', value: v }
  }
  if (v < 0) {
    return { label: `低于均价 ${Math.abs(v)}%`, tone: 'ok', value: v }
  }
  return { label: '持平同配均价', tone: 'neutral', value: 0 }
}

export function getParticipantRoleMeta(role) {
  return PARTICIPANT_ROLES[role] || { label: role || '成员', tone: 'neutral' }
}

export function isEscrowCardType(type) {
  return Object.values(ESCROW_CARD_TYPES).includes(type)
}

export function parseMetaObject(meta) {
  if (!meta) return null
  if (typeof meta === 'string') {
    try {
      return JSON.parse(meta)
    } catch {
      return null
    }
  }
  if (typeof meta === 'object') return meta
  return null
}

export function extractEscrowCard(message) {
  const meta = parseMetaObject(message?.meta)
  if (!meta || !isEscrowCardType(meta.yx_card_type)) {
    return null
  }
  let payload = meta.yx_card_payload
  if (typeof payload === 'string') {
    try {
      payload = JSON.parse(payload)
    } catch {
      payload = {}
    }
  }
  if (!payload || typeof payload !== 'object') {
    payload = {}
  }
  return {
    cardType: meta.yx_card_type,
    payload
  }
}

export function isSafeHttpUrl(url) {
  if (!url || typeof url !== 'string') return false
  const trimmed = url.trim()
  if (trimmed.startsWith('/') && !trimmed.startsWith('//')) return true
  try {
    const parsed = new URL(trimmed)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
  } catch {
    return false
  }
}
