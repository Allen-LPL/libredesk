import { defineStore } from 'pinia'
import { computed, reactive, ref } from 'vue'
import escrowApi from '@main/api/escrow'

export const useEscrowStore = defineStore('escrow', () => {
  const activeConversationUUID = ref('')
  const loading = ref(false)
  const copilotLoading = ref(false)
  const error = ref('')

  const detail = ref(null)
  const copilot = ref(null)
  const checkedItemIds = reactive({})

  const room = computed(() => detail.value?.room || null)
  const mode = computed(() => detail.value?.mode || 'ai')
  const participants = computed(() => detail.value?.participants || [])
  const currentStage = computed(() => room.value?.escrow_stage || 0)

  function getChecklistCheckedMap(conversationUUID) {
    if (!conversationUUID) return {}
    if (!checkedItemIds[conversationUUID]) {
      checkedItemIds[conversationUUID] = {}
    }
    return checkedItemIds[conversationUUID]
  }

  function toggleChecklistItem(conversationUUID, itemId) {
    if (!conversationUUID || !itemId) return
    const map = getChecklistCheckedMap(conversationUUID)
    map[itemId] = !map[itemId]
  }

  async function fetchEscrowDetail(conversationUUID) {
    if (!conversationUUID) {
      detail.value = null
      activeConversationUUID.value = ''
      return null
    }
    activeConversationUUID.value = conversationUUID
    loading.value = true
    error.value = ''
    try {
      const resp = await escrowApi.getEscrowRoom(conversationUUID)
      if (activeConversationUUID.value === conversationUUID) {
        detail.value = resp?.data?.data || null
      }
      return detail.value
    } catch (err) {
      if (activeConversationUUID.value === conversationUUID) {
        error.value = err?.response?.data?.message || err?.message || '加载担保信息失败'
      }
      return null
    } finally {
      if (activeConversationUUID.value === conversationUUID) {
        loading.value = false
      }
    }
  }

  async function fetchCopilot(conversationUUID) {
    if (!conversationUUID) {
      copilot.value = null
      return null
    }
    copilotLoading.value = true
    try {
      const resp = await escrowApi.getEscrowCopilot(conversationUUID)
      if (activeConversationUUID.value === conversationUUID || !activeConversationUUID.value) {
        copilot.value = resp?.data?.data || null
      }
      return copilot.value
    } catch {
      return null
    } finally {
      copilotLoading.value = false
    }
  }

  async function loadAll(conversationUUID) {
    if (!conversationUUID) return
    await Promise.all([fetchEscrowDetail(conversationUUID), fetchCopilot(conversationUUID)])
  }

  async function advanceStage(conversationUUID, payload) {
    const resp = await escrowApi.advanceEscrowStage(conversationUUID, payload)
    const data = resp?.data?.data
    if (data?.room && activeConversationUUID.value === conversationUUID) {
      if (!detail.value) {
        detail.value = { conversation_uuid: conversationUUID, mode: 'escrow', participants: [], room: data.room }
      } else {
        detail.value = { ...detail.value, room: data.room }
      }
      await fetchCopilot(conversationUUID)
    }
    return data
  }

  async function handoff(conversationUUID, payload = {}) {
    const resp = await escrowApi.handoffToEscrow(conversationUUID, payload)
    const data = resp?.data?.data
    if (data && activeConversationUUID.value === conversationUUID) {
      detail.value = {
        ...(detail.value || {}),
        conversation_uuid: conversationUUID,
        mode: data.mode || detail.value?.mode || 'human',
        assigned_user_id: data.assigned_agent?.id ?? detail.value?.assigned_user_id,
        assigned_agent_name: data.assigned_agent
          ? `${data.assigned_agent.first_name || ''} ${data.assigned_agent.last_name || ''}`.trim() ||
            data.assigned_agent.email
          : detail.value?.assigned_agent_name,
        room: data.room || detail.value?.room || null,
        participants: data.participants || detail.value?.participants || []
      }
      if (data.copilot) {
        copilot.value = data.copilot
      }
    }
    return data
  }

  async function pushCard(conversationUUID, cardType, payload, senderRole = 'agent') {
    const resp = await escrowApi.sendEscrowCard(conversationUUID, {
      card_type: cardType,
      payload,
      sender_role: senderRole
    })
    return resp?.data?.data
  }

  async function addParticipant(conversationUUID, payload) {
    const resp = await escrowApi.addEscrowParticipant(conversationUUID, payload)
    await fetchEscrowDetail(conversationUUID)
    return resp?.data?.data
  }

  async function toggleMuteParticipant(conversationUUID, userId, isMuted) {
    const resp = await escrowApi.muteEscrowParticipant(conversationUUID, userId, isMuted)
    const updated = resp?.data?.data
    if (updated && detail.value?.participants) {
      detail.value = {
        ...detail.value,
        participants: detail.value.participants.map((p) =>
          p.user_id === userId ? { ...p, is_muted: updated.is_muted } : p
        )
      }
    }
    return updated
  }

  async function removeParticipant(conversationUUID, userId) {
    await escrowApi.removeEscrowParticipant(conversationUUID, userId)
    if (detail.value?.participants) {
      detail.value = {
        ...detail.value,
        participants: detail.value.participants.filter((p) => p.user_id !== userId)
      }
    }
  }

  async function transferRoom(conversationUUID, payload) {
    const resp = await escrowApi.transferEscrowRoom(conversationUUID, payload)
    const updated = resp?.data?.data
    if (updated && activeConversationUUID.value === conversationUUID) {
      detail.value = updated
    }
    return updated
  }

  // Real-time WebSocket handlers
  function applyStageUpdatedEvent(conversationUUID, data) {
    if (!conversationUUID || activeConversationUUID.value !== conversationUUID) return
    if (data?.room) {
      detail.value = {
        ...(detail.value || { conversation_uuid: conversationUUID, mode: 'escrow', participants: [] }),
        room: data.room
      }
    } else if (detail.value?.room && data?.stage) {
      detail.value = {
        ...detail.value,
        room: {
          ...detail.value.room,
          escrow_stage: data.stage,
          stage_label: data.stage_label || detail.value.room.stage_label
        }
      }
    }
    fetchCopilot(conversationUUID)
  }

  function applyParticipantChangedEvent(conversationUUID, data) {
    if (!conversationUUID || activeConversationUUID.value !== conversationUUID) return
    if (Array.isArray(data?.participants)) {
      detail.value = {
        ...(detail.value || { conversation_uuid: conversationUUID, mode: 'escrow' }),
        participants: data.participants
      }
    } else {
      fetchEscrowDetail(conversationUUID)
    }
  }

  function applyCardEvent(conversationUUID, data) {
    if (!conversationUUID || activeConversationUUID.value !== conversationUUID) return
    if (data?.room) {
      detail.value = {
        ...(detail.value || { conversation_uuid: conversationUUID, mode: 'escrow', participants: [] }),
        room: data.room
      }
    }
  }

  function applyHandoffEvent(conversationUUID, data) {
    if (!conversationUUID || activeConversationUUID.value !== conversationUUID) return
    detail.value = {
      ...(detail.value || { conversation_uuid: conversationUUID }),
      mode: data?.mode || detail.value?.mode || 'human',
      room: data?.room || detail.value?.room || null,
      participants: Array.isArray(data?.participants)
        ? data.participants
        : detail.value?.participants || []
    }
    fetchCopilot(conversationUUID)
  }

  return {
    activeConversationUUID,
    loading,
    copilotLoading,
    error,
    detail,
    copilot,
    room,
    mode,
    participants,
    currentStage,
    checkedItemIds,
    getChecklistCheckedMap,
    toggleChecklistItem,
    fetchEscrowDetail,
    fetchCopilot,
    loadAll,
    advanceStage,
    handoff,
    pushCard,
    addParticipant,
    toggleMuteParticipant,
    removeParticipant,
    transferRoom,
    applyStageUpdatedEvent,
    applyParticipantChangedEvent,
    applyCardEvent,
    applyHandoffEvent
  }
})
