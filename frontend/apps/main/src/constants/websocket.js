export const WS_EVENT = {
    NEW_MESSAGE: 'new_message',
    NEW_CONVERSATION: 'new_conversation',
    MESSAGE_UPDATE: 'message_update',
    CONVERSATION_UPDATE: 'conversation_update',
    CONTACT_UPDATE: 'contact_update',
    CONVERSATION_SUBSCRIBE: 'conversation_subscribe',
    LIST_SUBSCRIBE_REPLACE: 'list_subscribe_replace',
    TYPING: 'typing',
    NEW_NOTIFICATION: 'new_notification',
    CONVERSATION_READ: 'conversation_read',
    AGENT_AVAILABILITY_UPDATE: 'agent_availability_update',

    // Multi-party escrow events (Go backend snake_case + colon aliases)
    ESCROW_MESSAGE: 'escrow_message',
    ESCROW_CARD: 'escrow_card',
    ESCROW_CARD_COLON: 'escrow:card',
    ESCROW_STAGE_UPDATE: 'escrow_stage_update',
    ESCROW_STAGE_UPDATED_COLON: 'escrow:stage_updated',
    ESCROW_PARTICIPANT_UPDATE: 'escrow_participant_update',
    ESCROW_PARTICIPANT_CHANGED_COLON: 'escrow:participant_changed',
    ESCROW_READ_RECEIPT: 'escrow_read_receipt',
    ESCROW_HANDOFF: 'escrow_handoff'
}

// Message types that should not be queued because they become stale quickly
export const WS_EPHEMERAL_TYPES = [
    WS_EVENT.TYPING,
]