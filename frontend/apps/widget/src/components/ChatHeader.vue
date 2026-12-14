<template>
  <div class="yx-widget-header flex items-center p-2 border-b border-border bg-background gap-2 relative">
    <div class="flex items-center gap-2 justify-start min-w-0">
      <Button
        type="button"
        @click="$emit('goBack')"
        variant="ghost"
        size="sm"
        class="shrink-0 rounded-[4px]"
        :aria-label="$t('globals.messages.goBack')"
      >
        <ArrowLeft class="size-4" />
      </Button>
      <img
        src="/images/youxuan-favicon.svg"
        alt="游选交易"
        class="size-6 shrink-0"
      />
      <ChatTitle />
    </div>
    <div class="flex items-center gap-1.5 ml-auto shrink-0">
      <span
        v-if="widgetStore.escrowMode === 'escrow' || widgetStore.escrowMode === 'human'"
        class="inline-flex items-center gap-1 rounded-[8px] border border-[#10B981]/30 bg-[#10B981]/12 px-2 py-0.5 text-[11px] font-semibold text-[#047857] dark:text-[#34D399] whitespace-nowrap shrink-0"
      >
        <ShieldCheck class="size-3" aria-hidden="true" />
        {{ widgetStore.escrowMode === 'escrow' ? '3人担保群' : '真人专服' }}
      </span>
      <Button
        v-else
        type="button"
        size="sm"
        class="h-7 rounded-[8px] bg-[#F5B82E] px-2.5 text-[11px] font-bold text-[#0B0E14] hover:bg-[#E5A61C] dark:hover:bg-[#FFCA4B] whitespace-nowrap shrink-0"
        :disabled="handoffLoading"
        @click="$emit('handoffEscrow')"
      >
        <Loader2 v-if="handoffLoading" class="mr-1 size-3 animate-spin" aria-hidden="true" />
        <Headset v-else class="mr-1 size-3" aria-hidden="true" />
        转接真人 / 担保群
      </Button>
      <DropdownMenu v-if="!widgetStore.isMobileFullScreen || canDownloadTranscript">
        <DropdownMenuTrigger as-child>
          <Button type="button" variant="ghost" size="sm" :aria-label="$t('globals.terms.more')">
            <Ellipsis class="size-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            v-if="!widgetStore.isMobileFullScreen"
            @select="widgetStore.toggleExpand"
          >
            <Minimize2 v-if="widgetStore.isExpanded" class="mr-2 h-4 w-4" aria-hidden="true" />
            <Maximize2 v-else class="mr-2 h-4 w-4" aria-hidden="true" />
            {{ widgetStore.isExpanded ? $t('globals.terms.collapse') : $t('globals.terms.expand') }}
          </DropdownMenuItem>
          <DropdownMenuItem
            v-if="canDownloadTranscript"
            :disabled="downloading"
            @select="downloadTranscript"
          >
            <Download class="mr-2 h-4 w-4" aria-hidden="true" />
            {{ $t('conversation.downloadTranscript') }}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <CloseWidgetButton />
    </div>
  </div>
</template>

<script setup>
import { Button } from '@shared-ui/components/ui/button'
import { ArrowLeft, Ellipsis, Maximize2, Minimize2, Download, Headset, Loader2, ShieldCheck } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem
} from '@shared-ui/components/ui/dropdown-menu'
import { useChatStore } from '@widget/store/chat.js'
import api from '@widget/api/index.js'
import { downloadBlobResponse, parseBlobError } from '@shared-ui/utils/file'
import { handleHTTPError } from '@shared-ui/utils/http'
import ChatTitle from './ChatTitle.vue'
import CloseWidgetButton from './CloseWidgetButton.vue'
import { useWidgetStore } from '@widget/store/widget.js'

const widgetStore = useWidgetStore()
const chatStore = useChatStore()
const downloading = ref(false)
const canDownloadTranscript = computed(
  () => widgetStore.config.features?.transcript && !!chatStore.currentConversation?.uuid
)

defineProps({
  handoffLoading: {
    type: Boolean,
    default: false
  }
})

const emit = defineEmits(['goBack', 'error', 'handoffEscrow'])
const downloadTranscript = async () => {
  if (downloading.value) return
  downloading.value = true
  try {
    const conversation = chatStore.currentConversation
    downloadBlobResponse(
      await api.downloadTranscript(conversation.uuid),
      `transcript-${conversation.reference_number || conversation.uuid}.txt`
    )
  } catch (error) {
    emit('error', handleHTTPError(await parseBlobError(error)).message)
  } finally {
    downloading.value = false
  }
}
</script>
