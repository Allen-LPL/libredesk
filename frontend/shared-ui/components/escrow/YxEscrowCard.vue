<script setup>
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowUpRight,
  Bot,
  CheckCircle2,
  Clock,
  FileSignature,
  Package,
  ShieldCheck,
  Star,
  UserCheck
} from 'lucide-vue-next'
import {
  ESCROW_CARD_TYPES,
  ESCROW_STAGE_CANCELED,
  formatMarketDeviation,
  formatPriceCents,
  getEscrowStageLabel,
  isSafeHttpUrl
} from './escrowCardUtils'

const props = defineProps({
  cardType: {
    type: String,
    required: true
  },
  payload: {
    type: Object,
    default: () => ({})
  },
  theme: {
    type: String,
    default: ''
  },
  interactive: {
    type: Boolean,
    default: true
  },
  submittingEval: {
    type: Boolean,
    default: false
  }
})

const emit = defineEmits(['submit-eval', 'open-link'])

const data = computed(() => props.payload || {})

const themeAttr = computed(() => {
  if (props.theme === 'dark' || props.theme === 'light') return props.theme
  return undefined
})

const stageNumber = computed(() => Number(data.value.stage || 1))
const stageDisplayLabel = computed(
  () => data.value.stage_label || getEscrowStageLabel(stageNumber.value)
)
const stageToneClass = computed(() => {
  if (stageNumber.value === ESCROW_STAGE_CANCELED) return 'yx-badge--danger'
  if (stageNumber.value === 5) return 'yx-badge--ok'
  if (stageNumber.value === 4) return 'yx-badge--gold'
  return 'yx-badge--primary'
})

const formattedPrice = computed(() => formatPriceCents(data.value.price_cents))

const marketDeviation = computed(() => {
  const raw =
    data.value.value_pct !== undefined
      ? data.value.value_pct
      : data.value.valuePct !== undefined
        ? data.value.valuePct
        : data.value.market_deviation_pct
  return formatMarketDeviation(raw)
})

const keyQuestions = computed(() =>
  Array.isArray(data.value.key_questions) ? data.value.key_questions.filter(Boolean) : []
)
const riskFlags = computed(() =>
  Array.isArray(data.value.risk_flags) ? data.value.risk_flags.filter(Boolean) : []
)
const recommendedActions = computed(() =>
  Array.isArray(data.value.recommended_actions)
    ? data.value.recommended_actions.filter(Boolean)
    : []
)
const highlights = computed(() =>
  Array.isArray(data.value.highlights) ? data.value.highlights.filter(Boolean) : []
)

const productLink = computed(() => (isSafeHttpUrl(data.value.url) ? data.value.url.trim() : ''))
const contractSignLink = computed(() =>
  isSafeHttpUrl(data.value.sign_url) ? data.value.sign_url.trim() : ''
)

const contractStatusLabel = computed(() => {
  const status = String(data.value.status || '').toLowerCase()
  if (data.value.buyer_signed && data.value.seller_signed) return '双方已签署'
  if (status === 'signed' || status === 'completed') return '已完成签署'
  if (status === 'void' || status === 'canceled') return '已作废'
  if (data.value.buyer_signed || data.value.seller_signed) return '待另一方签署'
  return '待签署'
})

// Eval card local state
const selectedScore = ref(Number(data.value.score || 0))
const hoveredScore = ref(0)
const evalComment = ref(data.value.comment || '')
const localSubmitted = ref(Boolean(data.value.submitted))

watch(
  () => props.payload,
  (next) => {
    if (!next) return
    selectedScore.value = Number(next.score || 0)
    evalComment.value = next.comment || ''
    localSubmitted.value = Boolean(next.submitted)
  },
  { deep: true }
)

const isEvalSubmitted = computed(() => Boolean(data.value.submitted) || localSubmitted.value)
const activeStars = computed(() => hoveredScore.value || selectedScore.value)

function selectStar(star) {
  if (!props.interactive || isEvalSubmitted.value || props.submittingEval) return
  selectedScore.value = star
}

function submitEvaluation() {
  if (!props.interactive || isEvalSubmitted.value || selectedScore.value < 1) return
  localSubmitted.value = true
  emit('submit-eval', {
    order_no: data.value.order_no || '',
    agent_name: data.value.agent_name || '',
    staff_code: data.value.staff_code || '',
    score: selectedScore.value,
    comment: evalComment.value.trim(),
    submitted: true
  })
}

function onOpenExternal(url, cardType) {
  emit('open-link', { url, cardType })
}
</script>

<template>
  <article
    class="yx-escrow-card"
    :class="`yx-escrow-card--${cardType}`"
    :data-theme="themeAttr"
    :data-card-type="cardType"
  >
    <!-- 1. AI Context Handoff Summary Card -->
    <template v-if="cardType === ESCROW_CARD_TYPES.HANDOFF_SUMMARY">
      <header class="yx-card-header">
        <div class="yx-card-title-row">
          <span class="yx-card-icon yx-card-icon--primary">
            <Bot class="size-3.5" aria-hidden="true" />
          </span>
          <span class="yx-card-heading">AI 上下文交接摘要</span>
        </div>
        <span v-if="data.product_code" class="yx-badge yx-badge--neutral yx-mono">
          {{ data.product_code }}
        </span>
      </header>

      <div class="yx-card-body">
        <p v-if="data.summary" class="yx-summary-text">{{ data.summary }}</p>

        <div v-if="data.buyer_intent" class="yx-meta-line">
          <span class="yx-meta-label">买家意向</span>
          <span class="yx-meta-value">{{ data.buyer_intent }}</span>
        </div>

        <div v-if="keyQuestions.length" class="yx-section">
          <div class="yx-section-title">重点关注问题</div>
          <ul class="yx-list">
            <li v-for="(q, idx) in keyQuestions" :key="`q-${idx}`" class="yx-list-item">
              <span class="yx-bullet" aria-hidden="true" />
              <span>{{ q }}</span>
            </li>
          </ul>
        </div>

        <div v-if="riskFlags.length" class="yx-section">
          <div class="yx-section-title yx-section-title--warn">
            <AlertTriangle class="size-3" aria-hidden="true" />
            <span>风控提示</span>
          </div>
          <div class="yx-chip-row">
            <span
              v-for="(flag, idx) in riskFlags"
              :key="`r-${idx}`"
              class="yx-badge yx-badge--warn"
            >
              {{ flag }}
            </span>
          </div>
        </div>

        <div v-if="recommendedActions.length" class="yx-section">
          <div class="yx-section-title">建议动作</div>
          <ul class="yx-list">
            <li v-for="(act, idx) in recommendedActions" :key="`a-${idx}`" class="yx-list-item">
              <CheckCircle2 class="size-3 shrink-0 yx-icon-ok" aria-hidden="true" />
              <span>{{ act }}</span>
            </li>
          </ul>
        </div>
      </div>
    </template>

    <!-- 2. Escrow Order Card -->
    <template v-else-if="cardType === ESCROW_CARD_TYPES.ORDER">
      <header class="yx-card-header">
        <div class="yx-card-title-row">
          <span class="yx-card-icon yx-card-icon--primary">
            <ShieldCheck class="size-3.5" aria-hidden="true" />
          </span>
          <span class="yx-card-heading">担保交易订单</span>
        </div>
        <span class="yx-badge" :class="stageToneClass">
          {{ stageDisplayLabel }}
        </span>
      </header>

      <div class="yx-card-body">
        <div class="yx-card-subject">{{ data.title || '游戏账号担保订单' }}</div>

        <div class="yx-price-row">
          <span class="yx-price yx-mono">{{ formattedPrice }}</span>
          <span
            v-if="marketDeviation"
            class="yx-badge yx-mono"
            :class="`yx-badge--${marketDeviation.tone}`"
          >
            {{ marketDeviation.label }}
          </span>
          <span v-if="data.insurance_label" class="yx-badge yx-badge--ok">
            {{ data.insurance_label }}
          </span>
        </div>

        <dl class="yx-kv-grid">
          <div class="yx-kv-item">
            <dt>订单编号</dt>
            <dd class="yx-mono">{{ data.order_no || '-' }}</dd>
          </div>
          <div v-if="data.game_alias" class="yx-kv-item">
            <dt>所属游戏</dt>
            <dd>{{ data.game_alias }}</dd>
          </div>
          <div v-if="data.product_code" class="yx-kv-item">
            <dt>商品编码</dt>
            <dd class="yx-mono">{{ data.product_code }}</dd>
          </div>
          <div v-if="data.buyer_name" class="yx-kv-item">
            <dt>买家</dt>
            <dd>{{ data.buyer_name }}</dd>
          </div>
          <div v-if="data.seller_name" class="yx-kv-item">
            <dt>卖家</dt>
            <dd>{{ data.seller_name }}</dd>
          </div>
        </dl>
      </div>
    </template>

    <!-- 3. Product Asset Card -->
    <template v-else-if="cardType === ESCROW_CARD_TYPES.PRODUCT">
      <header class="yx-card-header">
        <div class="yx-card-title-row">
          <span class="yx-card-icon yx-card-icon--gold">
            <Package class="size-3.5" aria-hidden="true" />
          </span>
          <span class="yx-card-heading">商品资产卡</span>
        </div>
        <span v-if="data.product_code" class="yx-badge yx-badge--neutral yx-mono">
          {{ data.product_code }}
        </span>
      </header>

      <div class="yx-card-body">
        <div class="yx-card-subject">{{ data.title || '游戏商品' }}</div>

        <div class="yx-price-row">
          <span class="yx-price yx-mono">{{ formattedPrice }}</span>
          <span
            v-if="marketDeviation"
            class="yx-badge yx-mono"
            :class="`yx-badge--${marketDeviation.tone}`"
          >
            {{ marketDeviation.label }}
          </span>
          <span v-if="data.server_label" class="yx-badge yx-badge--neutral">
            {{ data.server_label }}
          </span>
          <span v-if="data.game_alias" class="yx-badge yx-badge--neutral">
            {{ data.game_alias }}
          </span>
        </div>

        <div v-if="highlights.length" class="yx-chip-row">
          <span
            v-for="(tag, idx) in highlights"
            :key="`h-${idx}`"
            class="yx-chip"
          >
            {{ tag }}
          </span>
        </div>

        <div v-if="productLink" class="yx-card-footer">
          <a
            :href="productLink"
            target="_blank"
            rel="noopener noreferrer"
            class="yx-btn yx-btn--outline"
            @click="onOpenExternal(productLink, cardType)"
          >
            <span>查看商品详情</span>
            <ArrowUpRight class="size-3.5" aria-hidden="true" />
          </a>
        </div>
      </div>
    </template>

    <!-- 4. Fadada E-Contract Signing Card -->
    <template v-else-if="cardType === ESCROW_CARD_TYPES.CONTRACT">
      <header class="yx-card-header">
        <div class="yx-card-title-row">
          <span class="yx-card-icon yx-card-icon--gold">
            <FileSignature class="size-3.5" aria-hidden="true" />
          </span>
          <span class="yx-card-heading">法大大电子合同</span>
        </div>
        <span
          class="yx-badge"
          :class="data.buyer_signed && data.seller_signed ? 'yx-badge--ok' : 'yx-badge--gold'"
        >
          {{ contractStatusLabel }}
        </span>
      </header>

      <div class="yx-card-body">
        <dl class="yx-kv-grid">
          <div class="yx-kv-item">
            <dt>合同编号</dt>
            <dd class="yx-mono">{{ data.contract_no || '-' }}</dd>
          </div>
          <div class="yx-kv-item">
            <dt>关联订单</dt>
            <dd class="yx-mono">{{ data.order_no || '-' }}</dd>
          </div>
        </dl>

        <div class="yx-sign-pills">
          <span
            class="yx-sign-pill"
            :class="data.buyer_signed ? 'yx-sign-pill--done' : 'yx-sign-pill--pending'"
          >
            <CheckCircle2 v-if="data.buyer_signed" class="size-3" aria-hidden="true" />
            <Clock v-else class="size-3" aria-hidden="true" />
            <span>买家{{ data.buyer_signed ? '已签署' : '待签署' }}</span>
          </span>
          <span
            class="yx-sign-pill"
            :class="data.seller_signed ? 'yx-sign-pill--done' : 'yx-sign-pill--pending'"
          >
            <CheckCircle2 v-if="data.seller_signed" class="size-3" aria-hidden="true" />
            <Clock v-else class="size-3" aria-hidden="true" />
            <span>卖家{{ data.seller_signed ? '已签署' : '待签署' }}</span>
          </span>
        </div>

        <div v-if="contractSignLink" class="yx-card-footer">
          <a
            :href="contractSignLink"
            target="_blank"
            rel="noopener noreferrer"
            class="yx-btn yx-btn--primary"
            @click="onOpenExternal(contractSignLink, cardType)"
          >
            <span>前往签署合同</span>
            <ArrowUpRight class="size-3.5" aria-hidden="true" />
          </a>
        </div>
      </div>
    </template>

    <!-- 5. Service Evaluation Card -->
    <template v-else-if="cardType === ESCROW_CARD_TYPES.EVAL">
      <header class="yx-card-header">
        <div class="yx-card-title-row">
          <span class="yx-card-icon yx-card-icon--ok">
            <UserCheck class="size-3.5" aria-hidden="true" />
          </span>
          <span class="yx-card-heading">交易服务评价</span>
        </div>
        <span v-if="data.staff_code" class="yx-badge yx-badge--gold yx-mono">
          {{ data.staff_code }}
        </span>
      </header>

      <div class="yx-card-body">
        <div class="yx-eval-agent">
          <span>专员：{{ data.agent_name || '官方担保专员' }}</span>
          <span v-if="data.order_no" class="yx-meta-muted yx-mono">#{{ data.order_no }}</span>
        </div>

        <div
          class="yx-star-row"
          role="radiogroup"
          aria-label="服务评分"
          @mouseleave="hoveredScore = 0"
        >
          <button
            v-for="star in 5"
            :key="star"
            type="button"
            class="yx-star-btn"
            :class="{ 'is-active': star <= activeStars }"
            :disabled="!interactive || isEvalSubmitted || submittingEval"
            :aria-label="`${star} 星`"
            :aria-checked="selectedScore === star"
            role="radio"
            @mouseenter="interactive && !isEvalSubmitted ? (hoveredScore = star) : null"
            @click="selectStar(star)"
          >
            <Star
              class="size-4"
              :fill="star <= activeStars ? 'currentColor' : 'none'"
              aria-hidden="true"
            />
          </button>
          <span class="yx-star-score yx-mono">{{ selectedScore || 0 }}/5</span>
        </div>

        <template v-if="isEvalSubmitted">
          <div class="yx-eval-done">
            <CheckCircle2 class="size-3.5 shrink-0 yx-icon-ok" aria-hidden="true" />
            <span>已提交评价</span>
          </div>
          <p v-if="evalComment" class="yx-eval-comment">{{ evalComment }}</p>
        </template>

        <template v-else-if="interactive">
          <input
            v-model="evalComment"
            type="text"
            class="yx-eval-input"
            placeholder="可选：写下对本次担保服务的建议"
            maxlength="200"
            :disabled="submittingEval"
          />
          <div class="yx-card-footer">
            <button
              type="button"
              class="yx-btn yx-btn--primary"
              :disabled="selectedScore < 1 || submittingEval"
              @click="submitEvaluation"
            >
              提交评价
            </button>
          </div>
        </template>
      </div>
    </template>
  </article>
</template>

<style scoped>
.yx-escrow-card {
  /* DESIGN.md v4.0 Light (Global Daylight Alabaster) */
  --yx-card-bg: #ffffff;
  --yx-card-surface: #f4f6fa;
  --yx-card-elevated: #f1f5f9;
  --yx-card-border: #e6ecf4;
  --yx-card-border-strong: #cbd5e1;
  --yx-text-main: #0f172a;
  --yx-text-secondary: #475569;
  --yx-text-muted: #64748b;
  --yx-primary: #059669;
  --yx-primary-hi: #047857;
  --yx-primary-soft: rgba(5, 150, 105, 0.1);
  --yx-primary-line: rgba(5, 150, 105, 0.28);
  --yx-gold: #f5b82e;
  --yx-gold-hover: #e5a61c;
  --yx-gold-ink: #0b0e14;
  --yx-gold-text: #b45309;
  --yx-gold-soft: rgba(245, 184, 46, 0.14);
  --yx-price-ink: #0f172a;
  --yx-ok: #059669;
  --yx-ok-soft: rgba(5, 150, 105, 0.1);
  --yx-warn: #b45309;
  --yx-warn-soft: rgba(245, 158, 11, 0.12);
  --yx-danger: #ef4444;
  --yx-danger-soft: rgba(239, 68, 68, 0.12);

  width: 100%;
  min-width: 240px;
  max-width: 360px;
  border-radius: 14px;
  border: 1px solid var(--yx-card-border);
  background: var(--yx-card-bg);
  color: var(--yx-text-main);
  font-family:
    'Plus Jakarta Sans', 'HarmonyOS Sans SC', 'PingFang SC', 'Hiragino Sans GB',
    'Microsoft YaHei', -apple-system, sans-serif;
  overflow: hidden;
  text-align: left;
}

:global(.dark) .yx-escrow-card,
:global([data-theme='dark']) .yx-escrow-card,
.yx-escrow-card[data-theme='dark'] {
  /* DESIGN.md v4.0 Dark (Obsidian × TradeShield Emerald × Sovereign Gold) */
  --yx-card-bg: #121722;
  --yx-card-surface: #171e2c;
  --yx-card-elevated: #1d2638;
  --yx-card-border: rgba(255, 255, 255, 0.08);
  --yx-card-border-strong: rgba(255, 255, 255, 0.14);
  --yx-text-main: #f8fafc;
  --yx-text-secondary: #9aa6bc;
  --yx-text-muted: #64748b;
  --yx-primary: #10b981;
  --yx-primary-hi: #34d399;
  --yx-primary-soft: rgba(16, 185, 129, 0.12);
  --yx-primary-line: rgba(16, 185, 129, 0.32);
  --yx-gold: #f5b82e;
  --yx-gold-hover: #ffca4b;
  --yx-gold-ink: #0b0e14;
  --yx-gold-text: #f5b82e;
  --yx-gold-soft: rgba(245, 184, 46, 0.14);
  --yx-price-ink: #f5b82e;
  --yx-ok: #34d399;
  --yx-ok-soft: rgba(16, 185, 129, 0.12);
  --yx-warn: #f59e0b;
  --yx-warn-soft: rgba(245, 158, 11, 0.14);
  --yx-danger: #ef4444;
  --yx-danger-soft: rgba(239, 68, 68, 0.14);
}

@media (prefers-color-scheme: dark) {
  .yx-escrow-card:not([data-theme='light']) {
    --yx-card-bg: #121722;
    --yx-card-surface: #171e2c;
    --yx-card-elevated: #1d2638;
    --yx-card-border: rgba(255, 255, 255, 0.08);
    --yx-card-border-strong: rgba(255, 255, 255, 0.14);
    --yx-text-main: #f8fafc;
    --yx-text-secondary: #9aa6bc;
    --yx-text-muted: #64748b;
    --yx-primary: #10b981;
    --yx-primary-hi: #34d399;
    --yx-primary-soft: rgba(16, 185, 129, 0.12);
    --yx-primary-line: rgba(16, 185, 129, 0.32);
    --yx-gold: #f5b82e;
    --yx-gold-hover: #ffca4b;
    --yx-gold-ink: #0b0e14;
    --yx-gold-text: #f5b82e;
    --yx-gold-soft: rgba(245, 184, 46, 0.14);
    --yx-price-ink: #f5b82e;
    --yx-ok: #34d399;
    --yx-ok-soft: rgba(16, 185, 129, 0.12);
    --yx-warn: #f59e0b;
    --yx-warn-soft: rgba(245, 158, 11, 0.14);
    --yx-danger: #ef4444;
    --yx-danger-soft: rgba(239, 68, 68, 0.14);
  }
}

.yx-escrow-card[data-theme='light'] {
  --yx-card-bg: #ffffff;
  --yx-card-surface: #f4f6fa;
  --yx-card-elevated: #f1f5f9;
  --yx-card-border: #e6ecf4;
  --yx-card-border-strong: #cbd5e1;
  --yx-text-main: #0f172a;
  --yx-text-secondary: #475569;
  --yx-text-muted: #64748b;
  --yx-primary: #059669;
  --yx-primary-hi: #047857;
  --yx-primary-soft: rgba(5, 150, 105, 0.1);
  --yx-primary-line: rgba(5, 150, 105, 0.28);
  --yx-gold: #f5b82e;
  --yx-gold-hover: #e5a61c;
  --yx-gold-ink: #0b0e14;
  --yx-gold-text: #b45309;
  --yx-gold-soft: rgba(245, 184, 46, 0.14);
  --yx-price-ink: #0f172a;
  --yx-ok: #059669;
  --yx-ok-soft: rgba(5, 150, 105, 0.1);
  --yx-warn: #b45309;
  --yx-warn-soft: rgba(245, 158, 11, 0.12);
  --yx-danger: #ef4444;
  --yx-danger-soft: rgba(239, 68, 68, 0.12);
}

.yx-mono {
  font-family: 'JetBrains Mono', ui-monospace, SFMono-Regular, Menlo, monospace;
  font-variant-numeric: tabular-nums;
}

.yx-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  background: var(--yx-card-surface);
  border-bottom: 1px solid var(--yx-card-border);
}

.yx-card-title-row {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.yx-card-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 4px;
  flex-shrink: 0;
}

.yx-card-icon--primary {
  background: var(--yx-primary-soft);
  color: var(--yx-primary-hi);
}

.yx-card-icon--gold {
  background: var(--yx-gold-soft);
  color: var(--yx-gold-text);
}

.yx-card-icon--ok {
  background: var(--yx-ok-soft);
  color: var(--yx-ok);
}

.yx-card-heading {
  font-size: 12px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--yx-text-main);
  white-space: nowrap;
}

.yx-card-body {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding: 11px 12px;
  font-size: 13px;
  line-height: 1.5;
}

.yx-card-subject {
  font-size: 14px;
  font-weight: 700;
  line-height: 1.38;
  color: var(--yx-text-main);
  word-break: break-word;
}

.yx-summary-text {
  margin: 0;
  color: var(--yx-text-main);
  font-size: 13px;
  line-height: 1.55;
}

.yx-price-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.yx-price {
  font-size: 20px;
  font-weight: 900;
  line-height: 1.05;
  color: var(--yx-price-ink);
  letter-spacing: -0.02em;
}

.yx-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border-radius: 8px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.3;
  white-space: nowrap;
  flex-shrink: 0;
}

.yx-badge--primary {
  background: var(--yx-primary-soft);
  color: var(--yx-primary-hi);
  border: 1px solid var(--yx-primary-line);
}

.yx-badge--gold {
  background: var(--yx-gold-soft);
  color: var(--yx-gold-text);
}

.yx-badge--ok {
  background: var(--yx-ok-soft);
  color: var(--yx-ok);
}

.yx-badge--warn {
  background: var(--yx-warn-soft);
  color: var(--yx-warn);
}

.yx-badge--danger {
  background: var(--yx-danger-soft);
  color: var(--yx-danger);
}

.yx-badge--neutral {
  background: var(--yx-card-elevated);
  color: var(--yx-text-secondary);
  border: 1px solid var(--yx-card-border);
}

.yx-meta-line {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 4px;
  background: var(--yx-card-surface);
  border: 1px solid var(--yx-card-border);
  font-size: 12px;
}

.yx-meta-label {
  color: var(--yx-text-muted);
  flex-shrink: 0;
}

.yx-meta-value {
  color: var(--yx-text-main);
  font-weight: 600;
}

.yx-meta-muted {
  font-size: 11px;
  color: var(--yx-text-muted);
}

.yx-section {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.yx-section-title {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  font-weight: 700;
  color: var(--yx-text-muted);
  text-transform: uppercase;
  letter-spacing: 0.03em;
}

.yx-section-title--warn {
  color: var(--yx-warn);
}

.yx-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.yx-list-item {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 12px;
  color: var(--yx-text-secondary);
}

.yx-bullet {
  width: 4px;
  height: 4px;
  border-radius: 9999px;
  background: var(--yx-primary);
  margin-top: 7px;
  flex-shrink: 0;
}

.yx-icon-ok {
  color: var(--yx-ok);
  margin-top: 2px;
}

.yx-kv-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px 10px;
  margin: 0;
  padding: 8px;
  border-radius: 4px;
  background: var(--yx-card-surface);
  border: 1px solid var(--yx-card-border);
}

.yx-kv-item {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}

.yx-kv-item dt {
  font-size: 11px;
  color: var(--yx-text-muted);
}

.yx-kv-item dd {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--yx-text-main);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.yx-chip-row {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.yx-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 8px;
  background: var(--yx-card-elevated);
  border: 1px solid var(--yx-card-border);
  color: var(--yx-text-secondary);
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
}

.yx-sign-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.yx-sign-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 8px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  border: 1px solid var(--yx-card-border);
}

.yx-sign-pill--done {
  background: var(--yx-ok-soft);
  color: var(--yx-ok);
  border-color: var(--yx-primary-line);
}

.yx-sign-pill--pending {
  background: var(--yx-card-elevated);
  color: var(--yx-text-secondary);
}

.yx-eval-agent {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  font-weight: 600;
  color: var(--yx-text-secondary);
}

.yx-star-row {
  display: flex;
  align-items: center;
  gap: 4px;
}

.yx-star-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 4px;
  border: 1px solid var(--yx-card-border);
  background: var(--yx-card-elevated);
  color: var(--yx-text-muted);
  cursor: pointer;
  transition: color 0.15s ease, border-color 0.15s ease, transform 0.12s ease;
}

.yx-star-btn.is-active {
  color: var(--yx-gold-text);
  border-color: rgba(245, 184, 46, 0.45);
}

.yx-star-btn:disabled {
  cursor: default;
}

.yx-star-score {
  margin-left: 6px;
  font-size: 12px;
  font-weight: 700;
  color: var(--yx-text-main);
}

.yx-eval-input {
  width: 100%;
  padding: 6px 8px;
  border-radius: 4px;
  border: 1px solid var(--yx-card-border-strong);
  background: var(--yx-card-elevated);
  color: var(--yx-text-main);
  font-size: 12px;
  outline: none;
}

.yx-eval-input:focus {
  border-color: var(--yx-primary);
}

.yx-eval-done {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 600;
  color: var(--yx-ok);
}

.yx-eval-comment {
  margin: 0;
  padding: 6px 8px;
  border-radius: 4px;
  background: var(--yx-card-surface);
  color: var(--yx-text-secondary);
  font-size: 12px;
}

.yx-card-footer {
  display: flex;
  justify-content: flex-end;
  padding-top: 2px;
}

.yx-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  padding: 6px 12px;
  border-radius: 8px;
  font-size: 12px;
  font-weight: 700;
  text-decoration: none;
  white-space: nowrap;
  flex-shrink: 0;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, transform 0.12s ease;
}

.yx-btn:active:not(:disabled) {
  transform: translateY(1px);
}

.yx-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.yx-btn--primary {
  border: 1px solid transparent;
  background: var(--yx-gold);
  color: var(--yx-gold-ink);
}

.yx-btn--primary:hover:not(:disabled) {
  background: var(--yx-gold-hover);
}

.yx-btn--outline {
  border: 1px solid var(--yx-card-border-strong);
  background: var(--yx-card-elevated);
  color: var(--yx-text-main);
}

.yx-btn--outline:hover {
  border-color: var(--yx-primary);
  color: var(--yx-primary-hi);
}
</style>
