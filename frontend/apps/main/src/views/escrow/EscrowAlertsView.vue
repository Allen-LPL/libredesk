<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Clock,
  RefreshCw,
  ShieldAlert
} from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { formatPriceCents, getEscrowStageLabel } from '@shared-ui/components/escrow'
import escrowApi from '@main/api/escrow'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'

const router = useRouter()
const emitter = useEmitter()

const thresholdMinutes = ref(30)
const alerts = ref([])
const loading = ref(false)
const lastUpdatedAt = ref('')

const THRESHOLD_OPTIONS = [15, 30, 60, 120]

const criticalCount = computed(
  () => alerts.value.filter((item) => Number(item.stuck_minutes) >= 60).length
)

const totalAmountCents = computed(() =>
  alerts.value.reduce((sum, item) => sum + (Number(item.price_cents) || 0), 0)
)

function formatDuration(minutes) {
  const mins = Number(minutes) || 0
  if (mins < 60) return `${mins} 分钟`
  const h = Math.floor(mins / 60)
  const m = mins % 60
  return m > 0 ? `${h} 小时 ${m} 分` : `${h} 小时`
}

function durationToneClass(minutes) {
  const mins = Number(minutes) || 0
  if (mins >= 60) return 'bg-[#EF4444]/15 text-[#EF4444] border-[#EF4444]/30'
  return 'bg-[#F59E0B]/15 text-[#B45309] dark:text-[#F59E0B] border-[#F59E0B]/30'
}

async function fetchAlerts() {
  loading.value = true
  try {
    const resp = await escrowApi.getEscrowAlerts(thresholdMinutes.value)
    alerts.value = Array.isArray(resp?.data?.data) ? resp.data.data : []
    lastUpdatedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (err) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(err).message
    })
  } finally {
    loading.value = false
  }
}

function selectThreshold(minutes) {
  if (thresholdMinutes.value === minutes) return
  thresholdMinutes.value = minutes
  fetchAlerts()
}

function openConversation(uuid) {
  if (!uuid) return
  router.push(`/inboxes/all/conversation/${uuid}`)
}

onMounted(fetchAlerts)
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto p-4 md:p-6 space-y-4">
    <!-- Top Controls & KPI Strip -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <div class="flex items-center gap-2">
          <ShieldAlert class="size-5 text-[#F59E0B]" aria-hidden="true" />
          <h2 class="text-lg font-extrabold tracking-tight text-foreground">
            担保交易超时预警看板
          </h2>
        </div>
        <p class="text-xs text-muted-foreground mt-0.5">
          实时监控滞留超时的 3 人担保交易群（锁号 / 验号 / 换绑 / 签约），点击直达会话处理。
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <div class="inline-flex items-center rounded-[4px] border border-border bg-background p-0.5">
          <button
            v-for="mins in THRESHOLD_OPTIONS"
            :key="mins"
            type="button"
            class="rounded-[6px] px-2.5 py-1 text-xs font-semibold whitespace-nowrap shrink-0 transition-colors font-mono tabular-nums"
            :class="
              thresholdMinutes === mins
                ? 'bg-[#059669] text-white dark:bg-[#10B981] dark:text-[#0B0E14]'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="selectThreshold(mins)"
          >
            &ge; {{ mins }}m
          </button>
        </div>

        <Button
          type="button"
          variant="outline"
          size="sm"
          class="h-8 rounded-[4px] whitespace-nowrap"
          :disabled="loading"
          @click="fetchAlerts"
        >
          <RefreshCw class="mr-1.5 size-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </Button>
      </div>
    </div>

    <!-- Summary Cards -->
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
      <div class="rounded-[6px] border border-border bg-card p-3.5">
        <div class="text-xs text-muted-foreground">当前超时担保群</div>
        <div class="mt-1 font-mono text-2xl font-black text-foreground tabular-nums">
          {{ alerts.length }}
        </div>
      </div>
      <div class="rounded-[6px] border border-border bg-card p-3.5">
        <div class="text-xs text-muted-foreground">高危滞留 (&ge; 60 分钟)</div>
        <div class="mt-1 font-mono text-2xl font-black text-[#EF4444] tabular-nums">
          {{ criticalCount }}
        </div>
      </div>
      <div class="rounded-[6px] border border-border bg-card p-3.5">
        <div class="flex items-center justify-between text-xs text-muted-foreground">
          <span>涉及担保总额</span>
          <span v-if="lastUpdatedAt" class="font-mono tabular-nums">{{ lastUpdatedAt }}</span>
        </div>
        <div class="mt-1 font-mono text-2xl font-black text-[#B45309] dark:text-[#F5B82E] tabular-nums">
          {{ formatPriceCents(totalAmountCents) }}
        </div>
      </div>
    </div>

    <!-- Alerts Table -->
    <div class="rounded-[6px] border border-border bg-card overflow-hidden">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="border-b border-border bg-muted/50 text-muted-foreground">
            <tr>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">订单编号</th>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">游戏 / 商品码</th>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">担保金额</th>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">当前阶段</th>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">已滞留时长</th>
              <th class="px-4 py-2.5 font-semibold whitespace-nowrap">负责专员</th>
              <th class="px-4 py-2.5 font-semibold text-right whitespace-nowrap">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-if="loading && !alerts.length">
              <td colspan="7" class="px-4 py-10 text-center text-muted-foreground">
                正在加载超时预警数据...
              </td>
            </tr>
            <tr v-else-if="!alerts.length">
              <td colspan="7" class="px-4 py-10 text-center text-muted-foreground">
                <div class="flex flex-col items-center gap-2">
                  <Clock class="size-6 text-[#10B981]" aria-hidden="true" />
                  <span>当前阈值（{{ thresholdMinutes }} 分钟）下暂无超时滞留的担保交易群。</span>
                </div>
              </td>
            </tr>
            <tr
              v-for="item in alerts"
              :key="item.conversation_uuid || item.order_no"
              class="hover:bg-muted/30 transition-colors cursor-pointer"
              @click="openConversation(item.conversation_uuid)"
            >
              <td class="px-4 py-3 font-mono font-bold text-foreground tabular-nums whitespace-nowrap">
                {{ item.order_no }}
              </td>
              <td class="px-4 py-3 whitespace-nowrap">
                <div class="font-medium text-foreground">{{ item.game_alias || '-' }}</div>
                <div class="font-mono text-[11px] text-muted-foreground tabular-nums">
                  {{ item.product_code || '-' }}
                </div>
              </td>
              <td class="px-4 py-3 font-mono font-bold text-[#B45309] dark:text-[#F5B82E] tabular-nums whitespace-nowrap">
                {{ formatPriceCents(item.price_cents) }}
              </td>
              <td class="px-4 py-3 whitespace-nowrap">
                <span class="inline-flex items-center rounded-[6px] border border-[#10B981]/30 bg-[#10B981]/12 px-2 py-0.5 font-semibold text-[#047857] dark:text-[#34D399] whitespace-nowrap">
                  {{ item.escrow_stage }} · {{ item.stage_label || getEscrowStageLabel(item.escrow_stage) }}
                </span>
              </td>
              <td class="px-4 py-3 whitespace-nowrap">
                <span
                  class="inline-flex items-center gap-1 rounded-[2px] border px-2 py-0.5 font-mono font-bold tabular-nums"
                  :class="durationToneClass(item.stuck_minutes)"
                >
                  <AlertTriangle class="size-3" aria-hidden="true" />
                  {{ formatDuration(item.stuck_minutes) }}
                </span>
              </td>
              <td class="px-4 py-3 text-foreground whitespace-nowrap">
                {{ item.assigned_agent_name || (item.assigned_user_id ? `专员 #${item.assigned_user_id}` : '待分配') }}
              </td>
              <td class="px-4 py-3 text-right whitespace-nowrap">
                <Button
                  type="button"
                  size="sm"
                  class="h-7 rounded-[8px] bg-[#F5B82E] px-2.5 text-xs font-bold text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0"
                  @click.stop="openConversation(item.conversation_uuid)"
                >
                  进入处理
                  <ArrowUpRight class="ml-1 size-3.5" />
                </Button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
