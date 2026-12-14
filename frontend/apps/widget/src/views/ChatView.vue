<template>
  <div class="flex flex-col h-full">
    <!-- Chat header -->
    <ChatHeader
      :handoff-loading="isHandingOff"
      @goBack="goBack"
      @error="handleError"
      @handoffEscrow="handleHandoffEscrow"
    />

    <!-- Injected Product Context Link Bar -->
    <div
      v-if="contextLinkSummary"
      class="flex items-center justify-between gap-2 border-b border-border bg-muted/50 px-3 py-1.5 text-xs"
    >
      <div class="flex items-center gap-1.5 min-w-0">
        <Package class="size-3.5 shrink-0 text-[#059669] dark:text-[#10B981]" aria-hidden="true" />
        <span class="truncate font-medium text-foreground">{{ contextLinkSummary.title }}</span>
        <span
          v-if="contextLinkSummary.productCode"
          class="shrink-0 rounded-[6px] border border-border bg-background px-1.5 py-0.5 text-[10px] text-muted-foreground yx-tabular-nums whitespace-nowrap"
        >
          {{ contextLinkSummary.productCode }}
        </span>
      </div>
      <span
        v-if="contextLinkSummary.priceText"
        class="shrink-0 font-bold text-[#B45309] dark:text-[#F5B82E] yx-tabular-nums whitespace-nowrap"
      >
        {{ contextLinkSummary.priceText }}
      </span>
    </div>

    <ProactiveMessage
      v-if="showPreChatForm && proactive.pending"
      :pending="proactive.pending"
      class="px-4 pt-4"
    />

    <!-- Pre-chat form -->
    <PreChatForm
      v-if="showPreChatForm"
      @submit="handlePreChatFormSubmit"
      :exclude-default-fields="!!userStore.userSessionToken"
      :is-submitting="isInitializing"
      class="flex-1 min-h-0"
    />

    <!-- Messages container (when no pre-chat form) -->
    <ChatMessages
      v-else
      ref="chatMessages"
      :showPreChatForm="showPreChatForm"
      :handoff-form-submitting="isSubmittingHandoffForm"
      @suggested-reply="sendSuggestedReply"
      @handoff-form-submit="submitHandoffForm"
      @submit-eval="handleEvalSubmit"
    />

    <!-- Error display -->
    <WidgetError :errorMessage="errorMessage" />

    <!-- Message input (only when pre-chat form is not shown) -->
    <MessageInput
      v-if="!showPreChatForm && !isConversationClosed && !hasPendingHandoffForm"
      ref="messageInput"
      @error="handleError"
    />

    <!-- Closed conversation notice -->
    <div v-if="isConversationClosed" class="border-t p-4 text-center text-sm text-muted-foreground">
      {{ $t('widget.conversationClosed') }}
    </div>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { Package } from 'lucide-vue-next'
import { formatPriceCents } from '@shared-ui/components/escrow'
import { useWidgetStore } from '@widget/store/widget.js'
import { useUserStore } from '@widget/store/user.js'
import { useChatStore } from '@widget/store/chat.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api, { saveSession } from '@widget/api/index.js'
import WidgetError from '@widget/components/WidgetError.vue'
import ChatHeader from '@widget/components/ChatHeader.vue'
import ChatMessages from '@widget/components/ChatMessages.vue'
import MessageInput from '@widget/components/MessageInput.vue'
import PreChatForm from '@widget/components/PreChatForm.vue'
import ProactiveMessage from '@widget/components/ProactiveMessage.vue'
import { resolvePreChatForm } from '@widget/utils/preChatForm.js'

import { useProactiveStore } from '@widget/store/proactive.js'
const proactive = useProactiveStore()
const widgetStore = useWidgetStore()
const userStore = useUserStore()
const chatStore = useChatStore()
const errorMessage = ref('')
const messageInput = ref(null)
const preChatFormSubmitted = ref(false)
const isInitializing = ref(false)
const isSubmittingHandoffForm = ref(false)
const isHandingOff = ref(false)
const config = computed(() => widgetStore.config)

const contextLinkSummary = computed(() => {
  const ctx = widgetStore.contextLink
  if (!ctx || typeof ctx !== 'object') return null
  const title = ctx.title || ctx.product_code || ''
  if (!title && !ctx.price_cents) return null
  return {
    title: title || '当前咨询商品',
    productCode: ctx.product_code || '',
    priceText: ctx.price_cents ? formatPriceCents(ctx.price_cents) : ''
  }
})

// Determine if pre-chat form should be shown
const showPreChatForm = computed(() => {
  const preChatForm = resolvePreChatForm(
    config.value?.prechat_form,
    userStore.isVisitor
  )

  // Must be enabled and not submitted
  if (!preChatForm.enabled || preChatFormSubmitted.value) {
    return false
  }

  if (preChatForm.handoff_only) {
    return false
  }

  // Atleast one field must be enabled
  const hasEnabledFields = preChatForm.fields?.some((field) => field.enabled)
  if (!hasEnabledFields) {
    return false
  }

  const isAnonymous = !userStore.userSessionToken
  const isNewConversation = !!userStore.userSessionToken && !chatStore.currentConversation?.uuid
  return isAnonymous || isNewConversation
})

// Check if conversation is closed and replies are not allowed
const isConversationClosed = computed(() => {
  const status = chatStore.currentConversation?.status
  if (status !== 'Closed') return false

  const settingsKey = userStore.isVisitor ? 'visitors' : 'users'
  return config.value?.[settingsKey]?.prevent_reply_to_closed_conversation ?? false
})
const hasPendingHandoffForm = computed(() => {
  return !!chatStore.getCurrentConversationLastMessage?.meta?.handoff_form_pending
})

const goBack = () => {
  if (!chatStore.currentConversation?.uuid) proactive.abandon()
  widgetStore.navigateToMessages()
}

const handleError = (message) => {
  errorMessage.value = message
  if (message) {
    setTimeout(() => {
      errorMessage.value = ''
    }, 5000)
  }
}

const sendSuggestedReply = (reply) => {
  messageInput.value?.sendQuickReply(reply)
}

function normalizeEscrowRoomMessage(raw) {
  if (!raw) return null
  let parsedMeta = raw.meta
  if (typeof parsedMeta === 'string') {
    try {
      parsedMeta = JSON.parse(parsedMeta)
    } catch {
      parsedMeta = {}
    }
  }
  return {
    ...raw,
    uuid: raw.uuid || `escrow-${Date.now()}`,
    content_type: raw.content_type || 'text',
    attachments: Array.isArray(raw.attachments) ? raw.attachments : [],
    meta: parsedMeta || {},
    created_at: raw.created_at || new Date().toISOString(),
    author: raw.author || {
      id: raw.sender_id || 0,
      type: raw.sender_type === 'contact' ? 'contact' : 'agent',
      first_name: raw.sender_name || '官方担保专员',
      last_name: '',
      avatar_url: ''
    }
  }
}

const handleHandoffEscrow = async () => {
  if (isHandingOff.value) return
  isHandingOff.value = true
  errorMessage.value = ''
  try {
    let convUUID = chatStore.currentConversation?.uuid || ''
    const ctx = widgetStore.contextLink || {}

    if (!convUUID) {
      const sessionResp = await api.ensurePublicEscrowSession({
        buyer_name: `${userStore.firstName || ''} ${userStore.lastName || ''}`.trim() || '访客买家',
        buyer_email: userStore.email || '',
        context_link: Object.keys(ctx).length ? ctx : undefined
      })
      const sessionData = sessionResp?.data?.data
      if (sessionData?.conversation_uuid) {
        convUUID = sessionData.conversation_uuid
        const bootstrapConv = {
          uuid: convUUID,
          id: sessionData.conversation_id,
          status: 'Open',
          last_message: {
            content: '已开启一体化客服会话',
            created_at: new Date().toISOString(),
            author: { type: 'agent', first_name: '系统' }
          }
        }
        chatStore.addConversationToList(bootstrapConv)
        chatStore.setCurrentConversation(bootstrapConv)
        if (Array.isArray(sessionData.messages) && sessionData.messages.length) {
          chatStore.replaceMessages(sessionData.messages.map(normalizeEscrowRoomMessage))
        }
      }
    }

    if (!convUUID) {
      throw new Error('无法获取会话标识，请先发送一条咨询消息后再转接真人')
    }

    const handoffPayload = {
      reason: '买家点击转接真人客服 / 拉起 3 人担保群',
      product_id: ctx.product_id || undefined,
      product_code: ctx.product_code || undefined,
      game_alias: ctx.game_alias || undefined,
      title: ctx.title || undefined,
      price_cents: ctx.price_cents || undefined,
      insurance_label: ctx.insurance_label || undefined
    }
    const resp = await api.handoffPublicEscrowSession(convUUID, handoffPayload)
    const result = resp?.data?.data
    if (result?.mode) {
      widgetStore.setEscrowMode(result.mode)
    } else {
      widgetStore.setEscrowMode('human')
    }
    if (result?.card_message) {
      const cardMsg = normalizeEscrowRoomMessage(result.card_message)
      if (cardMsg) chatStore.addMessageToConversation(convUUID, cardMsg)
    }
  } catch (error) {
    errorMessage.value = handleHTTPError(error).message
  } finally {
    isHandingOff.value = false
  }
}

const handleEvalSubmit = async ({ message, evalPayload }) => {
  const convUUID = chatStore.currentConversation?.uuid
  if (!convUUID || !message?.uuid) return
  chatStore.replaceMessage(convUUID, message.uuid, {
    ...message,
    meta: {
      ...(message.meta || {}),
      yx_card_type: 'yx_eval_card',
      yx_card_payload: evalPayload
    }
  })
  try {
    await api.evaluatePublicEscrowSession(convUUID, {
      score: evalPayload.score,
      comment: evalPayload.comment || '',
      order_no: evalPayload.order_no || '',
      agent_name: evalPayload.agent_name || '',
      staff_code: evalPayload.staff_code || ''
    })
  } catch {
    // Evaluation state is already reflected locally.
  }
}

const submitHandoffForm = async ({ formData, message }) => {
  if (isSubmittingHandoffForm.value) return
  isSubmittingHandoffForm.value = true
  errorMessage.value = ''
  const uuid = chatStore.currentConversation.uuid
  try {
    await api.submitHandoffForm(uuid, formData)
    chatStore.replaceMessage(uuid, message.uuid, {
      ...message,
      meta: { ...message.meta, handoff_form_pending: false }
    })
    chatStore.handoffDraft = {}
  } catch (error) {
    errorMessage.value = handleHTTPError(error).message
  } finally {
    isSubmittingHandoffForm.value = false
  }
}

// Handle pre-chat form submission - init chat with form data and message
const handlePreChatFormSubmit = async ({ formData, message }) => {
  // Auto-submit with no message (e.g., all fields excluded) - just skip to chat
  if (!message) {
    preChatFormSubmitted.value = true
    return
  }

  isInitializing.value = true
  errorMessage.value = ''

  try {
    const payload = {
      message: message,
      ...proactive.replyPayload()
    }

    if (widgetStore.contextLink) {
      payload.context_link = widgetStore.contextLink
    }

    if (Object.keys(formData).length > 0) {
      payload.form_data = formData
    }

    const resp = await api.initChatConversation(payload)
    const {
      conversation,
      session_token,
      user,
      messages,
      business_hours_id,
      working_hours_utc_offset
    } = resp.data.data
    conversation.business_hours_id = business_hours_id
    conversation.working_hours_utc_offset = working_hours_utc_offset

    if (!userStore.userSessionToken && session_token) {
      saveSession(session_token, user, userStore, true)
    }

    chatStore.addConversationToList(conversation)
    chatStore.setCurrentConversation(conversation)
    chatStore.replaceMessages(messages)

    preChatFormSubmitted.value = true
    chatStore.preChatDraft = {}
    proactive.replied()
  } catch (error) {
    errorMessage.value = handleHTTPError(error).message
  } finally {
    isInitializing.value = false
  }
}
</script>
