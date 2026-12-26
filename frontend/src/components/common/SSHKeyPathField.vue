<script setup>
import { watch } from 'vue'
import { SelectSSHPrivateKey } from '../../../wailsjs/go/main/App'

const props = defineProps({
  modelValue: { type: String, default: '' },
  browse: { type: Boolean, default: true },
  placeholder: { type: String, default: '' },
  required: Boolean,
  maxlength: { type: [Number, String], default: undefined },
  id: String,
  describedBy: String,
  disabled: Boolean,
  invalid: Boolean,
  browseLabel: { type: String, default: '' },
  inputClass: { type: String, default: 'form-control' },
})
const emit = defineEmits(['update:modelValue'])
let browseRequest = 0
watch(() => [props.browse, props.disabled, props.modelValue], () => { browseRequest++ }, { flush: 'sync' })

async function browseFile() {
  if (!props.browse || props.disabled) return
  const request = ++browseRequest
  let path = ''
  try {
    path = await SelectSSHPrivateKey()
  } catch {
    return
  }
  if (path && request === browseRequest) emit('update:modelValue', path)
}
</script>

<template>
  <div class="ssh-key-path" :class="{ 'has-browse': browse, 'is-invalid': invalid, 'is-disabled': disabled }">
    <input
      :id="id"
      :value="modelValue"
      :class="[inputClass, 'ssh-key-input', { 'is-invalid': invalid }]"
      :style="browse ? { paddingRight: '34px' } : undefined"
      type="text"
      autocapitalize="none"
      autocorrect="off"
      spellcheck="false"
      :placeholder="placeholder"
      :required="required"
      :maxlength="maxlength"
      :disabled="disabled"
      :aria-describedby="describedBy"
      :aria-invalid="invalid ? 'true' : undefined"
      @input="emit('update:modelValue', $event.target.value)"
    />
    <button
      v-if="browse"
      type="button"
      class="ssh-key-browse"
      :disabled="disabled"
      :aria-label="browseLabel || 'Browse'"
      :title="browseLabel"
      @click="browseFile"
    >
      <i class="bi bi-folder2" aria-hidden="true"></i>
    </button>
  </div>
</template>

<style scoped>
.ssh-key-path {
  position: relative;
  display: flex;
  align-items: stretch;
  width: 100%;
  min-width: 0;
}
.ssh-key-path .ssh-key-input {
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
}
.ssh-key-browse {
  position: absolute;
  top: 1px;
  right: 1px;
  bottom: 1px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  padding: 0;
  border: 0;
  border-radius: 0 4px 4px 0;
  background: transparent;
  color: var(--lt-muted);
  font-size: 15px;
  line-height: 1;
  cursor: pointer;
}
.ssh-key-browse:hover:not(:disabled),
.ssh-key-browse:focus-visible {
  background: var(--lt-surface-soft);
  color: var(--lt-ink);
}
.ssh-key-browse:focus-visible {
  outline: 2px solid var(--lt-accent-ink);
  outline-offset: -2px;
}
.ssh-key-browse:disabled {
  opacity: .55;
  cursor: default;
}
</style>
