<script setup>
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowRight,
  ArrowRightLeft,
  Check,
  CheckSquare,
  ClipboardCheck,
  FileSignature,
  Loader2,
  Package,
  RefreshCw,
  Send,
  ShieldCheck,
  Square,
  Star,
  UserMinus,
  UserPlus,
  Users,
  Volume2,
  VolumeX,
  XCircle
} from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import {
  ESCROW_CARD_TYPES,
  ESCROW_STAGES,
  ESCROW_STAGE_CANCELED,
  formatPriceCents,
  getEscrowStageLabel,
  getNextEscrowStage,
  getParticipantRoleMeta
} from '@shared-ui/components/escrow'
import { useConversationStore } from '@main/stores/conversation'
import { useEscrowStore } from '@main/stores/escrow'
import { useUsersStore } from '@main/stores/users'
import { useUserStore } from '@main/stores/user'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'

const conversationStore = useConversationStore()
const escrowStore = useEscrowStore()
const usersStore = useUsersStore()
const userStore = useUserStore()
const emitter = useEmitter()

const conversationUUID = computed(() => conversationStore.current?.uuid || '')
const room = computed(() => escrowStore.room)
const participants = computed(() => escrowStore.participants)
const copilot = computed(() => escrowStore.copilot)
const currentStage = computed(() => room.value?.escrow_stage || 0)
const nextStage = computed(() => getNextEscrowStage(currentStage.value))
const nextStageLabel = computed(() => (nextStage.value ? getEscrowStageLabel(nextStage.value) : ''))
const isTerminalStage = computed(
  () => currentStage.value === 5 || currentStage.value === ESCROW_STAGE_CANCELED
)

const modeLabel = computed(() => {
  if (escrowStore.mode === 'escrow') return '交易群聊'
  if (escrowStore.mode === 'human') return '人工客服'
  return '智能客服'
})

const modeToneClass = computed(() => {
  if (escrowStore.mode === 'escrow') {
    return 'bg-[#10B981]/12 text-[#047857] dark:text-[#34D399] border-[#10B981]/30'
  }
  if (escrowStore.mode === 'human') {
    return 'bg-[#F5B82E]/15 text-[#B45309] dark:text-[#F5B82E] border-[#F5B82E]/35'
  }
  return 'bg-muted text-muted-foreground border-border'
})

const availableAgents = computed(() => {
  const list = usersStore.users || []
  return list.filter((u) => !u.type || u.type === 'agent')
})

const busyAction = ref('')
const stageNote = ref('')
const stageContractNo = ref('')
const confirmCancel = ref(false)

// Add participant form
const showAddParticipant = ref(false)
const participantForm = reactive({
  name: '',
  email: '',
  external_user_id: '',
  user_id: '',
  role: 'seller'
})

const activeAgentParticipants = computed(() =>
  participants.value.filter((p) => p.role === 'agent' || p.role === 'supervisor')
)

// Transfer agent state
const showTransfer = ref(false)
const transferFromAgentId = ref('')
const transferAgentId = ref('')
const transferNote = ref('')

// Quick Card Composer state
const activeCardDraftType = ref('')
const cardForm = reactive({
  order_no: '',
  product_id: '',
  product_code: '',
  title: '',
  game_alias: '',
  price_yuan: '',
  server_label: '',
  highlights: '',
  url: '',
  buyer_name: '',
  seller_name: '',
  insurance_label: '找回全额包赔',
  contract_no: '',
  sign_url: '',
  buyer_signed: false,
  seller_signed: false,
  agent_name: '',
  staff_code: ''
})

// Handoff quick form
const handoffOrderNo = ref('')
const handoffProductCode = ref('')
const handoffTitle = ref('')

function showToast(description, variant = 'success') {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description, variant })
}

function escapeHtml(str) {
  return String(str || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

watch(
  conversationUUID,
  (uuid) => {
    confirmCancel.value = false
    showAddParticipant.value = false
    showTransfer.value = false
    activeCardDraftType.value = ''
    if (uuid) {
      escrowStore.loadAll(uuid)
    }
  },
  { immediate: true }
)

const checkedMap = computed(() => escrowStore.getChecklistCheckedMap(conversationUUID.value))
const checklistItems = computed(() => copilot.value?.checklist || [])
const checkedCount = computed(
  () => checklistItems.value.filter((item) => checkedMap.value[item.id]).length
)

async function refreshAll() {
  if (!conversationUUID.value) return
  await escrowStore.loadAll(conversationUUID.value)
}

async function handleHandoff() {
  if (!conversationUUID.value || busyAction.value) return
  busyAction.value = 'handoff'
  try {
    const payload = {
      reason: '坐席手动发起 AI 交接并拉起担保流程'
    }
    if (handoffOrderNo.value.trim()) payload.order_no = handoffOrderNo.value.trim()
    if (handoffProductCode.value.trim()) payload.product_code = handoffProductCode.value.trim()
    if (handoffTitle.value.trim()) payload.title = handoffTitle.value.trim()

    const res = await escrowStore.handoff(conversationUUID.value, payload)
    if (res?.card_message) {
      conversationStore.pushEscrowMessage(conversationUUID.value, res.card_message)
    }
    handoffOrderNo.value = ''
    handoffProductCode.value = ''
    handoffTitle.value = ''
    showToast('已完成交接并生成 AI 上下文摘要卡')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

async function handleAdvanceStage(targetStage) {
  if (!conversationUUID.value || !targetStage || busyAction.value) return
  busyAction.value = `stage-${targetStage}`
  try {
    const payload = {
      stage: targetStage,
      note: stageNote.value.trim()
    }
    if (targetStage === 4 && stageContractNo.value.trim()) {
      payload.contract_no = stageContractNo.value.trim()
    }
    const res = await escrowStore.advanceStage(conversationUUID.value, payload)
    if (res?.audit_message) {
      conversationStore.pushEscrowMessage(conversationUUID.value, res.audit_message)
    }
    if (res?.eval_card_message) {
      conversationStore.pushEscrowMessage(conversationUUID.value, res.eval_card_message)
    }
    stageNote.value = ''
    stageContractNo.value = ''
    confirmCancel.value = false
    showToast(`担保进度已推进至「${getEscrowStageLabel(targetStage)}」`)
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

async function handleAddParticipant() {
  if (!conversationUUID.value || busyAction.value) return
  const userIdNum = Number(participantForm.user_id)
  if (
    !userIdNum &&
    !participantForm.email.trim() &&
    !participantForm.external_user_id.trim() &&
    !participantForm.name.trim()
  ) {
    showToast('请填写成员姓名、邮箱或用户 ID', 'destructive')
    return
  }
  busyAction.value = 'add-participant'
  try {
    const payload = {
      role: participantForm.role
    }
    if (userIdNum > 0) payload.user_id = userIdNum
    if (participantForm.name.trim()) payload.name = participantForm.name.trim()
    if (participantForm.email.trim()) payload.email = participantForm.email.trim()
    if (participantForm.external_user_id.trim()) {
      payload.external_user_id = participantForm.external_user_id.trim()
    }
    await escrowStore.addParticipant(conversationUUID.value, payload)
    participantForm.name = ''
    participantForm.email = ''
    participantForm.external_user_id = ''
    participantForm.user_id = ''
    showAddParticipant.value = false
    showToast('已拉入群成员')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

async function handleToggleMute(participant) {
  if (!conversationUUID.value || busyAction.value) return
  busyAction.value = `mute-${participant.user_id}`
  try {
    await escrowStore.toggleMuteParticipant(
      conversationUUID.value,
      participant.user_id,
      !participant.is_muted
    )
    showToast(participant.is_muted ? '已解除禁言' : '已禁言该成员')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

async function handleRemoveParticipant(participant) {
  if (!conversationUUID.value || busyAction.value) return
  busyAction.value = `remove-${participant.user_id}`
  try {
    await escrowStore.removeParticipant(conversationUUID.value, participant.user_id)
    showToast('已移出该成员')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

async function handleTransferAgent() {
  const targetId = Number(transferAgentId.value)
  if (!conversationUUID.value || !targetId || busyAction.value) return
  busyAction.value = 'transfer'
  try {
    const payload = {
      target_agent_id: targetId,
      note: transferNote.value.trim()
    }
    const fromId = Number(transferFromAgentId.value)
    if (fromId > 0) {
      payload.from_agent_id = fromId
    }
    await escrowStore.transferRoom(conversationUUID.value, payload)
    transferFromAgentId.value = ''
    transferAgentId.value = ''
    transferNote.value = ''
    showTransfer.value = false
    showToast('已转交群给指定专员')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

function openCardComposer(cardType) {
  if (activeCardDraftType.value === cardType) {
    activeCardDraftType.value = ''
    return
  }
  activeCardDraftType.value = cardType
  const buyer = participants.value.find((p) => p.role === 'buyer')
  const seller = participants.value.find((p) => p.role === 'seller')
  const currentAgentName =
    `${userStore.firstName || ''} ${userStore.lastName || ''}`.trim() ||
    escrowStore.detail?.assigned_agent_name ||
    '官方交易专员'

  cardForm.order_no = room.value?.order_no || `YX${Date.now().toString().slice(-8)}`
  cardForm.product_id = String(room.value?.product_id || '')
  cardForm.product_code = room.value?.product_code || copilot.value?.product_code || ''
  cardForm.game_alias = room.value?.game_alias || copilot.value?.game_alias || 'wzry'
  cardForm.price_yuan = room.value?.price_cents ? (room.value.price_cents / 100).toFixed(2) : ''
  cardForm.title = conversationStore.current?.subject || '游戏账号担保商品'
  cardForm.buyer_name = buyer?.display_name || conversationStore.currentContactName || '买家'
  cardForm.seller_name = seller?.display_name || '卖家'
  cardForm.contract_no = room.value?.contract_no || `FDD-${cardForm.order_no}`
  cardForm.sign_url = ''
  cardForm.agent_name = currentAgentName
  cardForm.staff_code = cardForm.staff_code || 'YX-8801'
}

async function submitCard() {
  if (!conversationUUID.value || !activeCardDraftType.value || busyAction.value) return
  const type = activeCardDraftType.value
  const priceCents = Math.max(0, Math.round(Number(cardForm.price_yuan || 0) * 100))

  let payload = {}
  if (type === ESCROW_CARD_TYPES.ORDER) {
    payload = {
      order_no: cardForm.order_no.trim(),
      product_code: cardForm.product_code.trim(),
      title: cardForm.title.trim(),
      game_alias: cardForm.game_alias.trim(),
      price_cents: priceCents,
      stage: currentStage.value || 1,
      buyer_name: cardForm.buyer_name.trim(),
      seller_name: cardForm.seller_name.trim(),
      insurance_label: cardForm.insurance_label.trim()
    }
  } else if (type === ESCROW_CARD_TYPES.PRODUCT) {
    payload = {
      product_id: Number(cardForm.product_id) || 0,
      product_code: cardForm.product_code.trim(),
      title: cardForm.title.trim(),
      game_alias: cardForm.game_alias.trim(),
      price_cents: priceCents,
      server_label: cardForm.server_label.trim(),
      highlights: cardForm.highlights
        .split(/[,，\n]/)
        .map((s) => s.trim())
        .filter(Boolean),
      url: cardForm.url.trim()
    }
  } else if (type === ESCROW_CARD_TYPES.CONTRACT) {
    payload = {
      contract_no: cardForm.contract_no.trim(),
      order_no: cardForm.order_no.trim(),
      status: cardForm.buyer_signed && cardForm.seller_signed ? 'signed' : 'pending',
      buyer_signed: Boolean(cardForm.buyer_signed),
      seller_signed: Boolean(cardForm.seller_signed),
      sign_url: cardForm.sign_url.trim()
    }
  } else if (type === ESCROW_CARD_TYPES.EVAL) {
    payload = {
      order_no: cardForm.order_no.trim(),
      agent_name: cardForm.agent_name.trim(),
      staff_code: cardForm.staff_code.trim(),
      submitted: false,
      score: 0,
      comment: ''
    }
  }

  busyAction.value = 'send-card'
  try {
    const msg = await escrowStore.pushCard(conversationUUID.value, type, payload)
    if (msg) {
      conversationStore.pushEscrowMessage(conversationUUID.value, msg)
    }
    activeCardDraftType.value = ''
    showToast('交易结构化卡片已推送至会话')
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    busyAction.value = ''
  }
}

function insertDraftReply(draft) {
  if (!draft?.content) return
  const html = draft.content
    .split('\n')
    .map((line) => `<p>${escapeHtml(line)}</p>`)
    .join('')
  emitter.emit(EMITTER_EVENTS.COPILOT_INSERT_REPLY, html)
  showToast(`已插入草稿：${draft.title}`)
}

function roleBadgeClasses(role) {
  const tone = getParticipantRoleMeta(role).tone
  if (tone === 'primary') {
    return 'bg-[#10B981]/12 text-[#047857] dark:text-[#34D399] border-[#10B981]/30'
  }
  if (tone === 'gold') {
    return 'bg-[#F5B82E]/15 text-[#B45309] dark:text-[#F5B82E] border-[#F5B82E]/35'
  }
  if (tone === 'ok') {
    return 'bg-[#10B981]/12 text-[#059669] dark:text-[#34D399] border-[#10B981]/30'
  }
  if (tone === 'warn') {
    return 'bg-[#F59E0B]/15 text-[#B45309] dark:text-[#F59E0B] border-[#F59E0B]/30'
  }
  return 'bg-muted text-muted-foreground border-border'
}

const onExternalCardPicker = (cardType) => {
  if (cardType) openCardComposer(cardType)
}

onMounted(() => {
  emitter.on(EMITTER_EVENTS.OPEN_ESCROW_CARD_PICKER, onExternalCardPicker)
})

onUnmounted(() => {
  emitter.off(EMITTER_EVENTS.OPEN_ESCROW_CARD_PICKER, onExternalCardPicker)
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto overscroll-contain text-xs">
    <!-- Top Status Header -->
    <div class="flex items-center justify-between gap-2 border-b border-border px-3 py-2.5">
      <div class="flex items-center gap-1.5 min-w-0">
        <ShieldCheck class="size-4 shrink-0 text-[#059669] dark:text-[#10B981]" aria-hidden="true" />
        <span class="truncate font-semibold text-foreground">群控制台</span>
      </div>
      <div class="flex items-center gap-1.5 shrink-0">
        <span
          class="inline-flex items-center rounded-[2px] border px-1.5 py-0.5 text-[11px] font-semibold whitespace-nowrap"
          :class="modeToneClass"
        >
          {{ modeLabel }}
        </span>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          class="size-6 text-muted-foreground"
          :disabled="escrowStore.loading"
          aria-label="刷新担保状态"
          @click="refreshAll"
        >
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': escrowStore.loading }" />
        </Button>
      </div>
    </div>

    <!-- Room Metadata or Handoff Bootstrap -->
    <section class="border-b border-border p-3 space-y-2.5">
      <template v-if="room">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <div class="text-[11px] text-muted-foreground">订单编号</div>
            <div class="font-mono font-bold text-foreground tabular-nums truncate">
              {{ room.order_no }}
            </div>
          </div>
          <div class="text-right shrink-0">
            <div class="text-[11px] text-muted-foreground">担保金额</div>
            <div class="font-mono text-sm font-black text-[#B45309] dark:text-[#F5B82E] tabular-nums">
              {{ formatPriceCents(room.price_cents) }}
            </div>
          </div>
        </div>
        <div class="grid grid-cols-2 gap-1.5 rounded-[4px] border border-border bg-muted/40 p-2 text-[11px]">
          <div>
            <span class="text-muted-foreground">游戏：</span>
            <span class="font-medium text-foreground">{{ room.game_alias || '-' }}</span>
          </div>
          <div class="truncate">
            <span class="text-muted-foreground">商品码：</span>
            <span class="font-mono font-medium text-foreground tabular-nums">{{ room.product_code || '-' }}</span>
          </div>
          <div v-if="room.contract_no" class="col-span-2 truncate">
            <span class="text-muted-foreground">法大大合同：</span>
            <span class="font-mono font-medium text-foreground tabular-nums">{{ room.contract_no }}</span>
          </div>
        </div>

        <!-- 5-Step Escrow State Machine -->
        <div class="space-y-2 pt-1">
          <div class="flex items-center justify-between">
            <span class="font-semibold text-foreground">担保进度状态机</span>
            <span
              class="rounded-[2px] px-1.5 py-0.5 font-mono text-[11px] font-bold tabular-nums"
              :class="
                currentStage === ESCROW_STAGE_CANCELED
                  ? 'bg-destructive/15 text-destructive'
                  : currentStage === 5
                    ? 'bg-[#10B981]/12 text-[#047857] dark:text-[#34D399]'
                    : 'bg-[#F5B82E]/15 text-[#B45309] dark:text-[#F5B82E]'
              "
            >
              {{ currentStage === ESCROW_STAGE_CANCELED ? '9 取消' : `${currentStage}/5 ${getEscrowStageLabel(currentStage)}` }}
            </span>
          </div>

          <ol class="grid grid-cols-5 gap-1" aria-label="担保五步进度">
            <li
              v-for="step in ESCROW_STAGES"
              :key="step.stage"
              class="flex flex-col items-center gap-1 rounded-[4px] border px-1 py-1.5 text-center transition-colors"
              :class="
                currentStage === ESCROW_STAGE_CANCELED
                  ? 'border-border bg-muted/30 text-muted-foreground'
                  : step.stage < currentStage
                    ? 'border-[#10B981]/35 bg-[#10B981]/12 text-[#047857] dark:text-[#34D399]'
                    : step.stage === currentStage
                      ? 'border-[#10B981] bg-[#10B981]/15 text-[#047857] dark:text-[#34D399] font-bold'
                      : 'border-border bg-background text-muted-foreground'
              "
            >
              <span class="font-mono text-[10px] leading-none tabular-nums">{{ step.stage }}</span>
              <span class="text-[11px] leading-tight whitespace-nowrap">{{ step.label }}</span>
            </li>
          </ol>

          <div v-if="!isTerminalStage && nextStage" class="space-y-1.5 pt-1">
            <Input
              v-if="nextStage === 4"
              v-model="stageContractNo"
              placeholder="法大大合同编号（可选）"
              class="h-7 rounded-[4px] text-xs font-mono"
            />
            <Input
              v-model="stageNote"
              placeholder="推进备注（可选，写入群内审计日志）"
              class="h-7 rounded-[4px] text-xs"
            />
            <div class="flex items-center gap-1.5">
              <Button
                type="button"
                size="sm"
                class="h-7 flex-1 rounded-[8px] bg-[#F5B82E] text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0 text-xs font-bold"
                :disabled="Boolean(busyAction)"
                @click="handleAdvanceStage(nextStage)"
              >
                <Loader2 v-if="busyAction === `stage-${nextStage}`" class="mr-1 size-3 animate-spin" />
                <ArrowRight v-else class="mr-1 size-3" />
                推进至 {{ nextStage }} {{ nextStageLabel }}
              </Button>
              <Button
                v-if="!confirmCancel"
                type="button"
                size="sm"
                variant="outline"
                class="h-7 rounded-[4px] px-2 text-destructive hover:text-destructive whitespace-nowrap text-xs"
                :disabled="Boolean(busyAction)"
                @click="confirmCancel = true"
              >
                <XCircle class="size-3.5" />
              </Button>
              <Button
                v-else
                type="button"
                size="sm"
                variant="destructive"
                class="h-7 rounded-[4px] px-2 whitespace-nowrap text-xs"
                :disabled="Boolean(busyAction)"
                @click="handleAdvanceStage(ESCROW_STAGE_CANCELED)"
              >
                确认取消
              </Button>
            </div>
          </div>
        </div>
      </template>

      <template v-else>
        <div class="rounded-[6px] border border-dashed border-border bg-muted/30 p-2.5 space-y-2">
          <div class="font-semibold text-foreground">尚未绑定担保订单</div>
          <p class="text-[11px] text-muted-foreground leading-relaxed">
            可一键生成售前咨询概要，或填写订单号升级为 交易群聊。
          </p>
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="handoffOrderNo" placeholder="订单号（可选）" class="h-7 rounded-[4px] text-xs font-mono" />
            <Input v-model="handoffProductCode" placeholder="商品编码（可选）" class="h-7 rounded-[4px] text-xs font-mono" />
          </div>
          <Input v-model="handoffTitle" placeholder="商品标题（可选）" class="h-7 rounded-[4px] text-xs" />
          <Button
            type="button"
            size="sm"
            class="h-7 w-full rounded-[8px] bg-[#F5B82E] text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0 text-xs font-bold"
            :disabled="Boolean(busyAction)"
            @click="handleHandoff"
          >
            <Loader2 v-if="busyAction === 'handoff'" class="mr-1 size-3 animate-spin" />
            <Users v-else class="mr-1 size-3" />
            转接人工 / 建立交易群聊
          </Button>
        </div>
      </template>
    </section>

    <!-- Multi-Party Participants Management -->
    <section class="border-b border-border p-3 space-y-2">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 font-semibold text-foreground">
          <Users class="size-3.5 text-muted-foreground" aria-hidden="true" />
          <span>多方成员</span>
          <span class="font-mono text-[11px] text-muted-foreground tabular-nums">
            ({{ participants.length }})
          </span>
        </div>
        <div class="flex items-center gap-1">
          <Button
            type="button"
            variant="outline"
            size="sm"
            class="h-6 rounded-[4px] px-2 text-[11px] whitespace-nowrap"
            @click="showAddParticipant = !showAddParticipant"
          >
            <UserPlus class="mr-1 size-3" />
            拉人
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            class="h-6 rounded-[4px] px-2 text-[11px] whitespace-nowrap"
            @click="showTransfer = !showTransfer"
          >
            <ArrowRightLeft class="mr-1 size-3" />
            转交
          </Button>
        </div>
      </div>

      <!-- Add Participant Inline Form -->
      <form
        v-if="showAddParticipant"
        class="rounded-[4px] border border-border bg-muted/40 p-2 space-y-1.5"
        @submit.prevent="handleAddParticipant"
      >
        <div class="grid grid-cols-2 gap-1.5">
          <select
            v-model="participantForm.role"
            class="h-7 rounded-[4px] border border-input bg-background px-2 text-xs text-foreground"
          >
            <option value="seller">卖家 (seller)</option>
            <option value="buyer">买家 (buyer)</option>
            <option value="agent">交易专员 (agent)</option>
            <option value="supervisor">主管监管 (supervisor)</option>
            <option value="ai_bot">AI 助理 (ai_bot)</option>
          </select>
          <Input
            v-model="participantForm.user_id"
            type="number"
            placeholder="内部用户 ID"
            class="h-7 rounded-[4px] text-xs font-mono"
          />
        </div>
        <div class="grid grid-cols-2 gap-1.5">
          <Input v-model="participantForm.name" placeholder="昵称 / 姓名" class="h-7 rounded-[4px] text-xs" />
          <Input v-model="participantForm.email" placeholder="邮箱（可选）" class="h-7 rounded-[4px] text-xs" />
        </div>
        <Input
          v-model="participantForm.external_user_id"
          placeholder="外部业务用户 ID（可选，如 seller_10086）"
          class="h-7 rounded-[4px] text-xs font-mono"
        />
        <div class="flex justify-end gap-1.5">
          <Button type="button" variant="ghost" size="sm" class="h-6 px-2 text-[11px]" @click="showAddParticipant = false">
            取消
          </Button>
          <Button
            type="submit"
            size="sm"
            class="h-6 rounded-[8px] bg-[#F5B82E] px-2.5 text-[11px] font-bold text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0"
            :disabled="busyAction === 'add-participant'"
          >
            确认拉入
          </Button>
        </div>
      </form>

      <!-- Transfer Agent Selector -->
      <form
        v-if="showTransfer"
        class="rounded-[4px] border border-border bg-muted/40 p-2 space-y-1.5"
        @submit.prevent="handleTransferAgent"
      >
        <select
          v-if="activeAgentParticipants.length"
          v-model="transferFromAgentId"
          class="h-7 w-full rounded-[4px] border border-input bg-background px-2 text-xs text-foreground"
        >
          <option value="">转交主负责人（默认保留原成员）</option>
          <option v-for="p in activeAgentParticipants" :key="p.user_id" :value="p.user_id">
            替换群内客服：{{ p.display_name || p.email || `客服 #${p.user_id}` }}
          </option>
        </select>
        <select
          v-model="transferAgentId"
          class="h-7 w-full rounded-[4px] border border-input bg-background px-2 text-xs text-foreground"
        >
          <option value="">选择接手交易专员...</option>
          <option v-for="agent in availableAgents" :key="agent.id" :value="agent.id">
            {{ `${agent.first_name || ''} ${agent.last_name || ''}`.trim() || agent.email }} (#{{ agent.id }})
          </option>
        </select>
        <Input v-model="transferNote" placeholder="转交交接说明（可选）" class="h-7 rounded-[4px] text-xs" />
        <div class="flex justify-end gap-1.5">
          <Button type="button" variant="ghost" size="sm" class="h-6 px-2 text-[11px]" @click="showTransfer = false">
            取消
          </Button>
          <Button
            type="submit"
            size="sm"
            class="h-6 rounded-[8px] bg-[#F5B82E] px-2.5 text-[11px] font-bold text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0"
            :disabled="!transferAgentId || busyAction === 'transfer'"
          >
            确认转交
          </Button>
        </div>
      </form>

      <!-- Participant List -->
      <ul v-if="participants.length" class="space-y-1.5">
        <li
          v-for="p in participants"
          :key="`${p.user_id}-${p.role}`"
          class="flex items-center justify-between gap-2 rounded-[4px] border border-border bg-background px-2 py-1.5"
        >
          <div class="flex items-center gap-1.5 min-w-0">
            <span
              class="size-2 shrink-0 rounded-full"
              :class="p.online ? 'bg-[#10B981]' : 'bg-muted-foreground/40'"
              :title="p.online ? '在线' : '离线'"
            />
            <span class="truncate font-medium text-foreground">
              {{ p.display_name || p.email || `用户 #${p.user_id}` }}
            </span>
            <span
              class="shrink-0 rounded-[2px] border px-1 py-0.5 text-[10px] font-semibold whitespace-nowrap"
              :class="roleBadgeClasses(p.role)"
            >
              {{ getParticipantRoleMeta(p.role).label }}
            </span>
            <span
              v-if="p.is_muted"
              class="shrink-0 rounded-[2px] bg-destructive/15 px-1 py-0.5 text-[10px] font-semibold text-destructive whitespace-nowrap"
            >
              已禁言
            </span>
          </div>
          <div class="flex items-center gap-0.5 shrink-0">
            <Button
              type="button"
              variant="ghost"
              size="icon"
              class="size-6 text-muted-foreground hover:text-foreground"
              :title="p.is_muted ? '解除禁言' : '禁言'"
              :disabled="Boolean(busyAction)"
              @click="handleToggleMute(p)"
            >
              <Volume2 v-if="p.is_muted" class="size-3.5 text-[#10B981]" />
              <VolumeX v-else class="size-3.5" />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              class="size-6 text-muted-foreground hover:text-destructive"
              title="移出群聊"
              :disabled="Boolean(busyAction)"
              @click="handleRemoveParticipant(p)"
            >
              <UserMinus class="size-3.5" />
            </Button>
          </div>
        </li>
      </ul>
      <div v-else class="text-[11px] text-muted-foreground">暂无多方成员记录</div>
    </section>

    <!-- One-Click Push Structured Cards -->
    <section class="border-b border-border p-3 space-y-2">
      <div class="flex items-center gap-1.5 font-semibold text-foreground">
        <Send class="size-3.5 text-muted-foreground" aria-hidden="true" />
        <span>一键推送交易卡片</span>
      </div>

      <div class="grid grid-cols-2 gap-1.5">
        <Button
          type="button"
          variant="outline"
          size="sm"
          class="h-7 justify-start rounded-[4px] px-2 text-[11px] whitespace-nowrap"
          :class="{ 'border-[#10B981] text-[#047857] dark:text-[#34D399]': activeCardDraftType === ESCROW_CARD_TYPES.ORDER }"
          @click="openCardComposer(ESCROW_CARD_TYPES.ORDER)"
        >
          <ShieldCheck class="mr-1.5 size-3.5 shrink-0" />
          推送订单卡
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          class="h-7 justify-start rounded-[4px] px-2 text-[11px] whitespace-nowrap"
          :class="{ 'border-[#10B981] text-[#047857] dark:text-[#34D399]': activeCardDraftType === ESCROW_CARD_TYPES.PRODUCT }"
          @click="openCardComposer(ESCROW_CARD_TYPES.PRODUCT)"
        >
          <Package class="mr-1.5 size-3.5 shrink-0" />
          推送商品卡
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          class="h-7 justify-start rounded-[4px] px-2 text-[11px] whitespace-nowrap"
          :class="{ 'border-[#10B981] text-[#047857] dark:text-[#34D399]': activeCardDraftType === ESCROW_CARD_TYPES.CONTRACT }"
          @click="openCardComposer(ESCROW_CARD_TYPES.CONTRACT)"
        >
          <FileSignature class="mr-1.5 size-3.5 shrink-0" />
          法大大合同卡
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          class="h-7 justify-start rounded-[4px] px-2 text-[11px] whitespace-nowrap"
          :class="{ 'border-[#10B981] text-[#047857] dark:text-[#34D399]': activeCardDraftType === ESCROW_CARD_TYPES.EVAL }"
          @click="openCardComposer(ESCROW_CARD_TYPES.EVAL)"
        >
          <Star class="mr-1.5 size-3.5 shrink-0" />
          推送评价卡
        </Button>
      </div>

      <!-- Compact Pre-filled Card Form -->
      <form
        v-if="activeCardDraftType"
        class="rounded-[4px] border border-border bg-muted/40 p-2.5 space-y-1.5"
        @submit.prevent="submitCard"
      >
        <template v-if="activeCardDraftType === ESCROW_CARD_TYPES.ORDER">
          <Input v-model="cardForm.order_no" required placeholder="订单号 *" class="h-7 rounded-[4px] text-xs font-mono" />
          <Input v-model="cardForm.title" required placeholder="订单标题 *" class="h-7 rounded-[4px] text-xs" />
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.game_alias" placeholder="游戏别名 (wzry)" class="h-7 rounded-[4px] text-xs" />
            <Input v-model="cardForm.price_yuan" type="number" step="0.01" placeholder="金额 (元)" class="h-7 rounded-[4px] text-xs font-mono" />
          </div>
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.buyer_name" placeholder="买家" class="h-7 rounded-[4px] text-xs" />
            <Input v-model="cardForm.seller_name" placeholder="卖家" class="h-7 rounded-[4px] text-xs" />
          </div>
          <Input v-model="cardForm.insurance_label" placeholder="包赔标签" class="h-7 rounded-[4px] text-xs" />
        </template>

        <template v-else-if="activeCardDraftType === ESCROW_CARD_TYPES.PRODUCT">
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.product_code" required placeholder="商品编码 *" class="h-7 rounded-[4px] text-xs font-mono" />
            <Input v-model="cardForm.price_yuan" type="number" step="0.01" placeholder="售价 (元)" class="h-7 rounded-[4px] text-xs font-mono" />
          </div>
          <Input v-model="cardForm.title" required placeholder="商品标题 *" class="h-7 rounded-[4px] text-xs" />
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.game_alias" placeholder="游戏别名" class="h-7 rounded-[4px] text-xs" />
            <Input v-model="cardForm.server_label" placeholder="区服 (如 iOS手Q)" class="h-7 rounded-[4px] text-xs" />
          </div>
          <Input v-model="cardForm.highlights" placeholder="核心亮点，逗号分隔" class="h-7 rounded-[4px] text-xs" />
          <Input v-model="cardForm.url" placeholder="商品详情链接 (https://...)" class="h-7 rounded-[4px] text-xs" />
        </template>

        <template v-else-if="activeCardDraftType === ESCROW_CARD_TYPES.CONTRACT">
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.contract_no" required placeholder="合同编号 *" class="h-7 rounded-[4px] text-xs font-mono" />
            <Input v-model="cardForm.order_no" required placeholder="订单号 *" class="h-7 rounded-[4px] text-xs font-mono" />
          </div>
          <Input v-model="cardForm.sign_url" placeholder="法大大签署链接 (https://...)" class="h-7 rounded-[4px] text-xs" />
          <div class="flex items-center gap-3 pt-0.5 text-[11px] text-muted-foreground">
            <label class="inline-flex items-center gap-1 cursor-pointer">
              <input v-model="cardForm.buyer_signed" type="checkbox" class="rounded" />
              买家已签
            </label>
            <label class="inline-flex items-center gap-1 cursor-pointer">
              <input v-model="cardForm.seller_signed" type="checkbox" class="rounded" />
              卖家已签
            </label>
          </div>
        </template>

        <template v-else-if="activeCardDraftType === ESCROW_CARD_TYPES.EVAL">
          <Input v-model="cardForm.order_no" required placeholder="订单号 *" class="h-7 rounded-[4px] text-xs font-mono" />
          <div class="grid grid-cols-2 gap-1.5">
            <Input v-model="cardForm.agent_name" placeholder="专员昵称" class="h-7 rounded-[4px] text-xs" />
            <Input v-model="cardForm.staff_code" placeholder="工号 (YX-8801)" class="h-7 rounded-[4px] text-xs font-mono" />
          </div>
        </template>

        <div class="flex justify-end gap-1.5 pt-1">
          <Button type="button" variant="ghost" size="sm" class="h-6 px-2 text-[11px]" @click="activeCardDraftType = ''">
            取消
          </Button>
          <Button
            type="submit"
            size="sm"
            class="h-6 rounded-[8px] bg-[#F5B82E] px-2.5 text-[11px] font-bold text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0"
            :disabled="busyAction === 'send-card'"
          >
            <Loader2 v-if="busyAction === 'send-card'" class="mr-1 size-3 animate-spin" />
            立即发送
          </Button>
        </div>
      </form>
    </section>

    <!-- AI Copilot Verification Checklist & Quick Drafts -->
    <section class="p-3 space-y-3">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 font-semibold text-foreground">
          <ClipboardCheck class="size-3.5 text-[#059669] dark:text-[#10B981]" aria-hidden="true" />
          <span>AI 副驾驶 · 验号清单</span>
        </div>
        <span
          v-if="checklistItems.length"
          class="font-mono text-[11px] text-muted-foreground tabular-nums"
        >
          {{ checkedCount }}/{{ checklistItems.length }}
        </span>
      </div>

      <div v-if="escrowStore.copilotLoading" class="flex items-center gap-2 py-2 text-muted-foreground">
        <Loader2 class="size-3.5 animate-spin" />
        <span>正在生成当前阶段验号清单与回复草稿...</span>
      </div>

      <template v-else-if="copilot">
        <!-- Risk Tips -->
        <div
          v-if="copilot.risk_tips?.length"
          class="rounded-[8px] border border-[#F59E0B]/30 bg-[#F59E0B]/10 p-2 space-y-1"
        >
          <div class="flex items-center gap-1 font-semibold text-[#B45309] dark:text-[#F59E0B] text-[11px]">
            <AlertTriangle class="size-3" aria-hidden="true" />
            <span>阶段风控提醒</span>
          </div>
          <ul class="space-y-0.5 text-[11px] text-foreground/90">
            <li v-for="(tip, i) in copilot.risk_tips" :key="`tip-${i}`">• {{ tip }}</li>
          </ul>
        </div>

        <!-- Interactive Verification Checklist -->
        <ul v-if="checklistItems.length" class="space-y-1.5">
          <li
            v-for="item in checklistItems"
            :key="item.id"
            class="rounded-[8px] border border-border bg-background p-2 transition-colors hover:border-[#10B981]/40"
          >
            <button
              type="button"
              class="flex w-full items-start gap-2 text-left"
              @click="escrowStore.toggleChecklistItem(conversationUUID, item.id)"
            >
              <CheckSquare
                v-if="checkedMap[item.id]"
                class="mt-0.5 size-3.5 shrink-0 text-[#10B981]"
                aria-hidden="true"
              />
              <Square v-else class="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div class="min-w-0 flex-1 space-y-0.5">
                <div class="flex items-center gap-1.5">
                  <span
                    class="font-medium leading-tight"
                    :class="checkedMap[item.id] ? 'line-through text-muted-foreground' : 'text-foreground'"
                  >
                    {{ item.title }}
                  </span>
                  <span
                    v-if="item.required"
                    class="rounded-[6px] bg-[#F5B82E]/15 px-1.5 py-0.5 text-[10px] font-semibold text-[#B45309] dark:text-[#F5B82E] whitespace-nowrap shrink-0"
                  >
                    必检
                  </span>
                </div>
                <p v-if="item.hint" class="text-[11px] text-muted-foreground leading-snug">
                  {{ item.hint }}
                </p>
              </div>
            </button>
          </li>
        </ul>

        <!-- Quick Reply Drafts -->
        <div v-if="copilot.reply_drafts?.length" class="space-y-1.5 pt-1">
          <div class="font-semibold text-foreground">阶段快捷草稿</div>
          <div
            v-for="draft in copilot.reply_drafts"
            :key="draft.id"
            class="rounded-[4px] border border-border bg-muted/30 p-2 space-y-1.5"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-foreground truncate">{{ draft.title }}</span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                class="h-6 rounded-[8px] px-2 text-[11px] whitespace-nowrap shrink-0 hover:border-[#10B981] hover:text-[#047857] dark:hover:text-[#34D399]"
                @click="insertDraftReply(draft)"
              >
                <Check class="mr-1 size-3" />
                插入草稿
              </Button>
            </div>
            <p class="text-[11px] text-muted-foreground line-clamp-3 leading-relaxed">
              {{ draft.content }}
            </p>
          </div>
        </div>
      </template>
    </section>
  </div>
</template>
