<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  currentPage: {
    type: Object,
    default: null
  },
  activePage: {
    type: String,
    required: true
  }
})

defineEmits(['new-tunnel', 'import-tunnel'])

const { t } = useI18n()

const showBetaBadge = computed(() => props.activePage === 'gateway')
const betaHint = computed(() => t('gateway.betaHint'))
</script>

<template>
  <header class="top-header">
    <div>
      <div class="page-title-row">
        <h1 class="page-title">{{ currentPage?.title }}</h1>
        <span
          v-if="showBetaBadge"
          class="page-title-beta"
          tabindex="0"
          :aria-label="`Beta: ${betaHint}`"
        >
          <span class="page-title-beta-dot" aria-hidden="true"></span>
          <span>Beta</span>
          <span class="page-title-beta-tooltip" role="tooltip">{{ betaHint }}</span>
        </span>
      </div>
      <p class="page-subtitle">{{ currentPage?.subtitle }}</p>
    </div>
    <div class="d-flex align-items-center gap-2">
      <button v-if="activePage === 'tunnels'" type="button" class="btn btn-outline-primary" @click="$emit('import-tunnel')">
        <i class="bi bi-file-earmark-plus me-1"></i>
        {{ $t('app.header.importTunnel') }}
      </button>
      <button v-if="activePage === 'tunnels'" type="button" class="btn btn-primary" @click="$emit('new-tunnel')">
        {{ $t('app.header.newTunnel') }}
      </button>
    </div>
  </header>
</template>

<style scoped>
.page-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 0.06rem;
}

.page-title-row .page-title {
  margin-bottom: 0;
}

.page-title-beta {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  border: 1px solid var(--lt-warning-border, #fde68a);
  background: var(--lt-warning-bg, #fffbeb);
  color: var(--lt-warning-ink, #b45309);
  font-size: 0.72rem;
  font-weight: 500;
  line-height: 1.35;
  letter-spacing: 0.01em;
  cursor: default;
  user-select: none;
  outline: none;
}

.page-title-beta:focus-visible {
  box-shadow: 0 0 0 2px var(--lt-warning-border, #fde68a);
}

.page-title-beta-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #f59e0b;
  flex-shrink: 0;
}

.page-title-beta-tooltip {
  position: absolute;
  left: 0;
  top: calc(100% + 6px);
  z-index: 30;
  width: max-content;
  max-width: 260px;
  padding: 0.45rem 0.65rem;
  border-radius: 7px;
  background: #1f2937;
  color: #f9fafb;
  font-size: 0.75rem;
  font-weight: 400;
  line-height: 1.45;
  white-space: normal;
  box-shadow: 0 6px 18px rgba(15, 23, 42, 0.22);
  opacity: 0;
  pointer-events: none;
  transform: translateY(3px);
  transition: opacity 150ms ease, transform 150ms ease;
}

.page-title-beta:hover .page-title-beta-tooltip,
.page-title-beta:focus-visible .page-title-beta-tooltip {
  opacity: 1;
  transform: translateY(0);
}
</style>
