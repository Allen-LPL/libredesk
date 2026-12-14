<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import {
  BadgeCheck,
  CheckCircle2,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  ShieldCheck,
  XCircle
} from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import escrowApi from '@main/api/escrow'
import { useUsersStore } from '@main/stores/users'
import { useUserStore } from '@main/stores/user'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'

const usersStore = useUsersStore()
const userStore = useUserStore()
const emitter = useEmitter()

const staffList = ref([])
const loading = ref(false)
const saving = ref(false)
const togglingId = ref(null)

const form = reactive({
  user_id: '',
  staff_code: '',
  display_name: '',
  qq_number: '',
  wx_id: '',
  is_active: true
})

const verifyCode = ref('')
const verifyResult = ref(null)
const verifying = ref(false)

const agents = computed(() => (usersStore.users || []).filter((u) => !u.type || u.type === 'agent'))

function showToast(description, variant = 'success') {
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description, variant })
}

async function fetchStaff() {
  loading.value = true
  try {
    const resp = await escrowApi.listEscrowStaff()
    staffList.value = Array.isArray(resp?.data?.data) ? resp.data.data : []
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    loading.value = false
  }
}

function resetForm() {
  form.user_id = String(userStore.userID || '')
  form.staff_code = ''
  form.display_name = ''
  form.qq_number = ''
  form.wx_id = ''
  form.is_active = true
}

function editStaff(item) {
  form.user_id = String(item.user_id || '')
  form.staff_code = item.staff_code || ''
  form.display_name = item.display_name || ''
  form.qq_number = item.qq_number || ''
  form.wx_id = item.wx_id || ''
  form.is_active = Boolean(item.is_active)
}

async function handleSave() {
  const code = form.staff_code.trim().toUpperCase()
  const name = form.display_name.trim()
  if (!code || !name) {
    showToast('请填写官方工号和展示名称', 'destructive')
    return
  }
  saving.value = true
  try {
    await escrowApi.upsertEscrowStaff({
      user_id: Number(form.user_id) || userStore.userID || 0,
      staff_code: code,
      display_name: name,
      qq_number: form.qq_number.trim(),
      wx_id: form.wx_id.trim(),
      is_active: Boolean(form.is_active)
    })
    showToast(`官方客服工号 ${code} 已保存`)
    resetForm()
    await fetchStaff()
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    saving.value = false
  }
}

async function handleToggleActive(item) {
  if (togglingId.value) return
  togglingId.value = item.id || item.staff_code
  try {
    await escrowApi.upsertEscrowStaff({
      user_id: item.user_id,
      staff_code: item.staff_code,
      display_name: item.display_name,
      qq_number: item.qq_number || '',
      wx_id: item.wx_id || '',
      is_active: !item.is_active
    })
    showToast(`工号 ${item.staff_code} 已${item.is_active ? '停用' : '启用'}`)
    await fetchStaff()
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    togglingId.value = null
  }
}

async function handleVerifyPreview() {
  const query = verifyCode.value.trim()
  if (!query) return
  verifying.value = true
  try {
    const resp = await escrowApi.verifyEscrowStaff({ code: query })
    verifyResult.value = resp?.data?.data || null
  } catch (err) {
    showToast(handleHTTPError(err).message, 'destructive')
  } finally {
    verifying.value = false
  }
}

onMounted(() => {
  resetForm()
  fetchStaff()
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto p-4 md:p-6 space-y-5">
    <!-- Header -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <div class="flex items-center gap-2">
          <BadgeCheck class="size-5 text-[#059669] dark:text-[#10B981]" aria-hidden="true" />
          <h2 class="text-lg font-extrabold tracking-tight text-foreground">
            官方客服工号与防诈骗核验管理
          </h2>
        </div>
        <p class="text-xs text-muted-foreground mt-0.5">
          维护官方担保交易专员工号（如 YX-8801）、企业 QQ 与微信，供买家在公开核验页实时验证真伪。
        </p>
      </div>

      <Button
        type="button"
        variant="outline"
        size="sm"
        class="h-8 rounded-[4px] whitespace-nowrap"
        :disabled="loading"
        @click="fetchStaff"
      >
        <RefreshCw class="mr-1.5 size-3.5" :class="{ 'animate-spin': loading }" />
        刷新列表
      </Button>
    </div>

    <div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
      <!-- Upsert Form -->
      <form
        class="rounded-[6px] border border-border bg-card p-4 space-y-3"
        @submit.prevent="handleSave"
      >
        <div class="flex items-center justify-between">
          <span class="text-sm font-bold text-foreground">新增 / 编辑官方工号</span>
          <Button type="button" variant="ghost" size="sm" class="h-6 px-2 text-xs" @click="resetForm">
            重置
          </Button>
        </div>

        <div class="space-y-1">
          <label class="text-xs font-medium text-muted-foreground">关联坐席账号</label>
          <select
            v-model="form.user_id"
            class="h-8 w-full rounded-[4px] border border-input bg-background px-2 text-xs text-foreground"
          >
            <option value="">当前登录坐席</option>
            <option v-for="agent in agents" :key="agent.id" :value="String(agent.id)">
              {{ `${agent.first_name || ''} ${agent.last_name || ''}`.trim() || agent.email }} (#{{ agent.id }})
            </option>
          </select>
        </div>

        <div class="space-y-1">
          <label class="text-xs font-medium text-muted-foreground">官方防诈工号 *</label>
          <Input
            v-model="form.staff_code"
            required
            placeholder="例如 YX-8801"
            class="h-8 rounded-[4px] text-xs font-mono uppercase"
          />
        </div>

        <div class="space-y-1">
          <label class="text-xs font-medium text-muted-foreground">专员展示名称 *</label>
          <Input
            v-model="form.display_name"
            required
            placeholder="例如 金牌担保专员·林澜"
            class="h-8 rounded-[4px] text-xs"
          />
        </div>

        <div class="grid grid-cols-2 gap-2">
          <div class="space-y-1">
            <label class="text-xs font-medium text-muted-foreground">官方 QQ</label>
            <Input
              v-model="form.qq_number"
              placeholder="选填"
              class="h-8 rounded-[4px] text-xs font-mono"
            />
          </div>
          <div class="space-y-1">
            <label class="text-xs font-medium text-muted-foreground">官方微信号</label>
            <Input
              v-model="form.wx_id"
              placeholder="选填"
              class="h-8 rounded-[4px] text-xs font-mono"
            />
          </div>
        </div>

        <label class="flex items-center gap-2 pt-1 text-xs text-foreground cursor-pointer">
          <input v-model="form.is_active" type="checkbox" class="rounded" />
          <span>启用该工号（公开防诈核验接口可验证通过）</span>
        </label>

        <Button
          type="submit"
          size="sm"
          class="h-8 w-full rounded-[8px] bg-[#F5B82E] text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0 font-bold"
          :disabled="saving"
        >
          <Plus class="mr-1.5 size-3.5" />
          {{ saving ? '保存中...' : '保存官方工号' }}
        </Button>

        <!-- Quick Public Verify Tester -->
        <div class="border-t border-border pt-3 space-y-2">
          <div class="flex items-center gap-1.5 text-xs font-semibold text-foreground">
            <ShieldCheck class="size-3.5 text-[#10B981]" aria-hidden="true" />
            <span>公开核验模拟</span>
          </div>
          <div class="flex gap-1.5">
            <Input
              v-model="verifyCode"
              placeholder="输入工号测试，如 YX-8801"
              class="h-8 rounded-[4px] text-xs font-mono"
              @keydown.enter.prevent="handleVerifyPreview"
            />
            <Button
              type="button"
              variant="outline"
              size="sm"
              class="h-8 rounded-[4px] px-2.5 whitespace-nowrap"
              :disabled="verifying"
              @click="handleVerifyPreview"
            >
              <Search class="size-3.5" />
            </Button>
          </div>
          <div
            v-if="verifyResult"
            class="rounded-[4px] border p-2 text-xs"
            :class="
              verifyResult.verified
                ? 'border-[#10B981]/30 bg-[#10B981]/12 text-[#047857] dark:text-[#34D399]'
                : 'border-[#EF4444]/30 bg-[#EF4444]/10 text-[#EF4444]'
            "
          >
            <div class="font-semibold">
              {{ verifyResult.verified ? `核验通过：${verifyResult.display_name} (${verifyResult.staff_code})` : '未核验通过 / 警惕仿冒' }}
            </div>
            <div v-if="verifyResult.warning_tip" class="mt-0.5 text-[11px] opacity-90">
              {{ verifyResult.warning_tip }}
            </div>
          </div>
        </div>
      </form>

      <!-- Staff Identity Table -->
      <div class="lg:col-span-2 rounded-[6px] border border-border bg-card overflow-hidden">
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-border bg-muted/50 text-muted-foreground">
              <tr>
                <th class="px-4 py-2.5 font-semibold whitespace-nowrap">工号</th>
                <th class="px-4 py-2.5 font-semibold whitespace-nowrap">专员名称</th>
                <th class="px-4 py-2.5 font-semibold whitespace-nowrap">官方 QQ / 微信</th>
                <th class="px-4 py-2.5 font-semibold whitespace-nowrap">状态</th>
                <th class="px-4 py-2.5 font-semibold text-right whitespace-nowrap">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr v-if="loading && !staffList.length">
                <td colspan="5" class="px-4 py-10 text-center text-muted-foreground">
                  正在加载官方客服工号...
                </td>
              </tr>
              <tr v-else-if="!staffList.length">
                <td colspan="5" class="px-4 py-10 text-center text-muted-foreground">
                  暂未录入官方客服工号，请在左侧表单添加。
                </td>
              </tr>
              <tr v-for="item in staffList" :key="item.id || item.staff_code" class="hover:bg-muted/30">
                <td class="px-4 py-3 font-mono font-bold text-[#B45309] dark:text-[#F5B82E] tabular-nums whitespace-nowrap">
                  {{ item.staff_code }}
                </td>
                <td class="px-4 py-3 whitespace-nowrap">
                  <div class="font-semibold text-foreground">{{ item.display_name }}</div>
                  <div class="font-mono text-[11px] text-muted-foreground tabular-nums">
                    User #{{ item.user_id }}
                  </div>
                </td>
                <td class="px-4 py-3 font-mono text-[11px] text-muted-foreground tabular-nums whitespace-nowrap">
                  <div>QQ: {{ item.qq_number || '-' }}</div>
                  <div>WX: {{ item.wx_id || '-' }}</div>
                </td>
                <td class="px-4 py-3 whitespace-nowrap">
                  <span
                    class="inline-flex items-center gap-1 rounded-[2px] border px-2 py-0.5 text-[11px] font-semibold"
                    :class="
                      item.is_active
                        ? 'border-[#10B981]/30 bg-[#10B981]/12 text-[#047857] dark:text-[#34D399]'
                        : 'border-border bg-muted text-muted-foreground'
                    "
                  >
                    <CheckCircle2 v-if="item.is_active" class="size-3" aria-hidden="true" />
                    <XCircle v-else class="size-3" aria-hidden="true" />
                    {{ item.is_active ? '生效中' : '已停用' }}
                  </span>
                </td>
                <td class="px-4 py-3 text-right whitespace-nowrap">
                  <div class="inline-flex items-center gap-1.5">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      class="h-7 rounded-[4px] px-2 text-xs whitespace-nowrap"
                      @click="editStaff(item)"
                    >
                      <Pencil class="mr-1 size-3" />
                      编辑
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      class="h-7 rounded-[4px] px-2 text-xs whitespace-nowrap"
                      :disabled="togglingId === (item.id || item.staff_code)"
                      @click="handleToggleActive(item)"
                    >
                      {{ item.is_active ? '停用' : '启用' }}
                    </Button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </div>
</template>
