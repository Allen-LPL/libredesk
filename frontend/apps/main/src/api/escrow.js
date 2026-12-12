import { http, AI_TIMEOUT } from '@main/api/index.js'

const encode = (value) => encodeURIComponent(String(value))

export function getEscrowRoom(uuid) {
  return http.get(`/api/v1/conversations/${encode(uuid)}/escrow`)
}

export function advanceEscrowStage(uuid, data) {
  return http.put(`/api/v1/conversations/${encode(uuid)}/escrow/stage`, data)
}

export function sendEscrowCard(uuid, data) {
  return http.post(`/api/v1/conversations/${encode(uuid)}/escrow/cards`, data)
}

export function handoffToEscrow(uuid, data = {}) {
  return http.post(`/api/v1/conversations/${encode(uuid)}/handoff-escrow`, data, {
    timeout: AI_TIMEOUT
  })
}

export function addEscrowParticipant(uuid, data) {
  return http.post(`/api/v1/conversations/${encode(uuid)}/escrow/participants`, data)
}

export function muteEscrowParticipant(uuid, userId, isMuted) {
  return http.put(
    `/api/v1/conversations/${encode(uuid)}/escrow/participants/${encode(userId)}/mute`,
    { is_muted: Boolean(isMuted) }
  )
}

export function removeEscrowParticipant(uuid, userId) {
  return http.delete(
    `/api/v1/conversations/${encode(uuid)}/escrow/participants/${encode(userId)}`
  )
}

export function transferEscrowRoom(uuid, data) {
  return http.put(`/api/v1/conversations/${encode(uuid)}/escrow/transfer`, data)
}

export function getEscrowCopilot(uuid) {
  return http.get(`/api/v1/conversations/${encode(uuid)}/escrow/copilot`)
}

export function getEscrowAlerts(thresholdMinutes = 30) {
  return http.get('/api/v1/escrow/alerts', {
    params: { threshold_minutes: thresholdMinutes }
  })
}

export function listEscrowStaff() {
  return http.get('/api/v1/escrow/staff')
}

export function upsertEscrowStaff(data) {
  return http.post('/api/v1/escrow/staff', data)
}

export function verifyEscrowStaff(params) {
  return http.get('/api/v1/public/staff/verify', { params })
}

export default {
  getEscrowRoom,
  advanceEscrowStage,
  sendEscrowCard,
  handoffToEscrow,
  addEscrowParticipant,
  muteEscrowParticipant,
  removeEscrowParticipant,
  transferEscrowRoom,
  getEscrowCopilot,
  getEscrowAlerts,
  listEscrowStaff,
  upsertEscrowStaff,
  verifyEscrowStaff
}
