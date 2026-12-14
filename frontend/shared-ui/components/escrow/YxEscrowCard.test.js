// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import {
  YxEscrowCard,
  ESCROW_CARD_TYPES,
  extractEscrowCard,
  formatMarketDeviation,
  formatPriceCents,
  canTransitionEscrowStage
} from './index'

let app
let container

function mountCard(props, listeners = {}) {
  container = document.createElement('div')
  document.body.append(container)
  app = createApp({
    render() {
      return h(YxEscrowCard, { ...props, ...listeners })
    }
  })
  app.mount(container)
  return container
}

afterEach(() => {
  app?.unmount()
  container?.remove()
  app = null
  container = null
})

describe('escrowCardUtils', () => {
  it('formats price_cents with currency symbol and two decimals', () => {
    expect(formatPriceCents(388800)).toBe('¥3,888.00')
    expect(formatPriceCents(0)).toBe('¥0.00')
    expect(formatPriceCents(9950)).toBe('¥99.50')
  })

  it('extracts structured card metadata from both object and JSON string meta', () => {
    const objMsg = {
      meta: {
        yx_card_type: ESCROW_CARD_TYPES.ORDER,
        yx_card_payload: { order_no: 'YX1001', price_cents: 120000 }
      }
    }
    expect(extractEscrowCard(objMsg)).toEqual({
      cardType: 'yx_order_card',
      payload: { order_no: 'YX1001', price_cents: 120000 }
    })

    const strMsg = {
      meta: JSON.stringify({
        yx_card_type: ESCROW_CARD_TYPES.PRODUCT,
        yx_card_payload: JSON.stringify({ product_code: 'WZ-99', title: 'V10 Full Skin' })
      })
    }
    expect(extractEscrowCard(strMsg)).toEqual({
      cardType: 'yx_product_card',
      payload: { product_code: 'WZ-99', title: 'V10 Full Skin' }
    })

    expect(extractEscrowCard({ meta: { yx_card_type: 'unknown' } })).toBeNull()
  })

  it('validates 5-step escrow state transitions and cancel transitions', () => {
    expect(canTransitionEscrowStage(1, 2)).toBe(true)
    expect(canTransitionEscrowStage(2, 3)).toBe(true)
    expect(canTransitionEscrowStage(3, 9)).toBe(true)
    expect(canTransitionEscrowStage(1, 4)).toBe(false)
    expect(canTransitionEscrowStage(5, 9)).toBe(false)
    expect(canTransitionEscrowStage(9, 2)).toBe(false)
  })

  it('formats positive and negative market deviation signs accurately', () => {
    expect(formatMarketDeviation(12)).toEqual({ label: '高于均价 +12%', tone: 'warn', value: 12 })
    expect(formatMarketDeviation(-18)).toEqual({ label: '低于均价 18%', tone: 'ok', value: -18 })
    expect(formatMarketDeviation(0)).toEqual({ label: '持平同配均价', tone: 'neutral', value: 0 })
    expect(formatMarketDeviation(undefined)).toBeNull()
  })
})

describe('YxEscrowCard renders all 5 card types in dark and light themes', () => {
  it('renders yx_handoff_summary with intent, questions, risk flags, and actions', () => {
    const el = mountCard({
      cardType: ESCROW_CARD_TYPES.HANDOFF_SUMMARY,
      theme: 'dark',
      payload: {
        summary: '买家已确认预算并要求核验二次实名状态',
        buyer_intent: '立即下单担保',
        product_code: 'WZRY-8801',
        key_questions: ['是否支持二次实名', '能否走法大大包赔合同'],
        risk_flags: ['高客单需人工核验实名'],
        recommended_actions: ['拉卖家进群', '发送验号清单']
      }
    })

    const card = el.querySelector('article')
    expect(card.getAttribute('data-theme')).toBe('dark')
    expect(card.getAttribute('data-card-type')).toBe('yx_handoff_summary')
    expect(el.textContent).toContain('AI 上下文交接摘要')
    expect(el.textContent).toContain('WZRY-8801')
    expect(el.textContent).toContain('立即下单担保')
    expect(el.textContent).toContain('是否支持二次实名')
    expect(el.textContent).toContain('高客单需人工核验实名')
    expect(el.textContent).toContain('拉卖家进群')
    expect(el.querySelectorAll('svg').length).toBeGreaterThan(0)
  })

  it('renders yx_order_card with formatted tabular-nums price, stage badge, and insurance', () => {
    const el = mountCard({
      cardType: ESCROW_CARD_TYPES.ORDER,
      theme: 'light',
      payload: {
        order_no: 'ORD-20261213-01',
        product_code: 'WZ-5521',
        title: '王者荣耀 V10 荣耀典藏全皮号',
        game_alias: 'wzry',
        price_cents: 528000,
        stage: 2,
        buyer_name: '买家小陈',
        seller_name: '卖家老周',
        insurance_label: '找回全额包赔'
      }
    })

    expect(el.querySelector('article').getAttribute('data-theme')).toBe('light')
    expect(el.textContent).toContain('ORD-20261213-01')
    expect(el.textContent).toContain('¥5,280.00')
    expect(el.textContent).toContain('验号')
    expect(el.textContent).toContain('找回全额包赔')
    expect(el.textContent).toContain('买家小陈')
    expect(el.textContent).toContain('卖家老周')
  })

  it('renders yx_product_card with highlights and safe jump link', () => {
    const el = mountCard({
      cardType: ESCROW_CARD_TYPES.PRODUCT,
      payload: {
        product_id: 901,
        product_code: 'YS-3012',
        title: '原神全满命五星典藏号',
        game_alias: 'yuanshen',
        price_cents: 199900,
        server_label: '天空岛官服',
        highlights: ['可二次实名', '零封号记录'],
        value_pct: -14,
        url: 'https://example.com/account/yuanshen/901'
      }
    })

    expect(el.textContent).toContain('YS-3012')
    expect(el.textContent).toContain('¥1,999.00')
    expect(el.textContent).toContain('低于均价 14%')
    expect(el.textContent).toContain('天空岛官服')
    expect(el.textContent).toContain('可二次实名')
    const anchor = el.querySelector('a')
    expect(anchor).not.toBeNull()
    expect(anchor.getAttribute('href')).toBe('https://example.com/account/yuanshen/901')
  })

  it('renders yx_contract_card with buyer/seller signing pills and sign link', () => {
    const el = mountCard({
      cardType: ESCROW_CARD_TYPES.CONTRACT,
      payload: {
        contract_no: 'FDD-998877',
        order_no: 'ORD-20261213-01',
        status: 'pending',
        buyer_signed: true,
        seller_signed: false,
        sign_url: 'https://fadada.example.com/sign/998877'
      }
    })

    expect(el.textContent).toContain('FDD-998877')
    expect(el.textContent).toContain('买家已签署')
    expect(el.textContent).toContain('卖家待签署')
    expect(el.querySelector('a')?.getAttribute('href')).toBe('https://fadada.example.com/sign/998877')
  })

  it('renders yx_eval_card interactively and emits submit-eval on star selection and submit', async () => {
    const onSubmitEval = vi.fn()
    const el = mountCard(
      {
        cardType: ESCROW_CARD_TYPES.EVAL,
        interactive: true,
        payload: {
          order_no: 'ORD-20261213-01',
          agent_name: '林澜',
          staff_code: 'YX-8801',
          submitted: false,
          score: 0,
          comment: ''
        }
      },
      { onSubmitEval }
    )

    expect(el.textContent).toContain('YX-8801')
    expect(el.textContent).toContain('林澜')

    const stars = el.querySelectorAll('button[role="radio"]')
    expect(stars).toHaveLength(5)
    stars[4].click()
    await nextTick()

    const input = el.querySelector('input')
    input.value = '验号非常专业'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    const submitBtn = Array.from(el.querySelectorAll('button')).find((b) =>
      b.textContent.includes('提交评价')
    )
    expect(submitBtn.disabled).toBe(false)
    submitBtn.click()
    await nextTick()

    expect(onSubmitEval).toHaveBeenCalledOnce()
    expect(onSubmitEval).toHaveBeenCalledWith({
      order_no: 'ORD-20261213-01',
      agent_name: '林澜',
      staff_code: 'YX-8801',
      score: 5,
      comment: '验号非常专业',
      submitted: true
    })
    expect(el.textContent).toContain('已提交评价')
  })
})
