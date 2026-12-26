<script setup>
import { ref } from 'vue'
import BootstrapSelect from '../src/components/common/BootstrapSelect.vue'

const value = ref(0)
const shown = ref(true)
const updates = ref(0)
const options = ref([
  { value: 0, label: 'zero' },
  { value: '0', label: 'zero-str' },
  { value: '', label: 'empty' },
  { value: 'a', label: 'alpha', disabled: true },
  { value: 'z', label: 'zulu' },
])

function onUpdate(next) {
  updates.value += 1
  value.value = next
}

window.__set = (next) => { value.value = next }
window.__options = (next) => { options.value = next }
window.__value = () => value.value
window.__updates = () => updates.value
window.__hide = () => { shown.value = false }
</script>

<template>
  <div id="spacer"></div>
  <BootstrapSelect v-if="shown" id="demo" required :model-value="value" :options="options" @update:model-value="onUpdate" />
</template>
