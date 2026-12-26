<script setup>
import { computed, ref, nextTick, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatAddress } from '../../utils/select-display'
const props = defineProps({ modelValue: null, options: {type:Array, default:()=>[]}, placeholder:String, disabled:Boolean, required:Boolean, invalid:Boolean, id:String, size:String, searchable:Boolean, searchPlaceholder:String, emptyText:String, menuFitContent:Boolean })
const emit = defineEmits(['update:modelValue','change'])
const { t } = useI18n()
const uid = 'select-' + Math.random().toString(36).slice(2)
const trigger = ref(null), menu = ref(null), searchInput = ref(null), open = ref(false), query = ref(''), style = ref({})
const selected = computed(()=>props.options.find(o=>Object.is(o.value,props.modelValue) && !o.disabled))
const visibleOptions = computed(()=>{
  if(!props.searchable) return props.options
  const q = query.value.trim().toLowerCase()
  if(!q) return props.options
  return props.options.filter(o=>String(o.searchText ?? `${o.label ?? ''} ${o.description ?? ''}`).toLowerCase().includes(q))
})
const missing = computed(()=>props.required && !selected.value)
const attempted = ref(false)
function validate(){ attempted.value=true; if(missing.value){trigger.value?.focus(); return false} return true }
defineExpose({validate})
function close(focus=false){open.value=false;query.value='';if(focus)trigger.value?.focus()}
const MENU_GAP = 4
const MENU_MAX = 240
const MENU_PAD = 3
const MENU_BORDER = 1
function fitHeight(available){
  const el = menu.value
  if(!el) return available
  if(props.searchable) return available
  const items = [...el.querySelectorAll('.bootstrap-select-option')]
  let used = MENU_PAD * 2 + MENU_BORDER * 2, height = 0, clipped = false
  for(const item of items){
    const h = item.offsetHeight
    if(used + h > available && height > 0){ clipped = true; break }
    if(used + h > available){ clipped = true }
    used += h
    height += h
    if(used >= available){ clipped = true; break }
  }
  if(!height && items.length){
    const h = Math.min(items[0].offsetHeight, Math.max(0, available - MENU_PAD * 2 - MENU_BORDER * 2))
    return Math.min(available, h + MENU_PAD + MENU_BORDER * 2)
  }
  // When clipped, drop the bottom padding so the next option never peeks in.
  const chrome = clipped ? MENU_PAD + MENU_BORDER * 2 : MENU_PAD * 2 + MENU_BORDER * 2
  return Math.min(available, height + chrome)
}
function optionName(option){
 return [option?.label, option?.description].filter(Boolean).join(" · ")
}
function place(){
 if(!open.value)return
 const el=trigger.value
 if(!el?.getClientRects().length){close();return}
 const region = el.closest('.connection-scroll')
 if(region){
  const bounds = region.getBoundingClientRect(), triggerBounds = el.getBoundingClientRect()
  if(triggerBounds.bottom <= bounds.top || triggerBounds.top >= bounds.bottom){close();return}
 }
 const r=el.getBoundingClientRect(), below=window.innerHeight-r.bottom-MENU_GAP-8, above=r.top-MENU_GAP-8
 const maxH=props.searchable?280:MENU_MAX
 const up=below<maxH && above>below
 const available=Math.max(0, Math.min(maxH, up?above:below))
 if(props.menuFitContent){
  const maxW=Math.max(r.width, Math.min(280, window.innerWidth - 16))
  const measuredW=menu.value ? Math.max(r.width, menu.value.offsetWidth) : r.width
  const menuW=Math.min(measuredW, maxW)
  const left=Math.max(8, Math.min(r.left, window.innerWidth - menuW - 8))
  style.value={left:left+'px',minWidth:r.width+'px',width:'max-content',maxWidth:maxW+'px',maxHeight:fitHeight(available)+'px',top:up?'auto':(r.bottom+MENU_GAP)+'px',bottom:up?(window.innerHeight-r.top+MENU_GAP)+'px':'auto'}
  return
 }
 style.value={left:r.left+'px',width:r.width+'px',maxHeight:fitHeight(available)+'px',top:up?'auto':(r.bottom+MENU_GAP)+'px',bottom:up?(window.innerHeight-r.top+MENU_GAP)+'px':'auto'}
}
function items(){return [...(menu.value?.querySelectorAll('button:not(:disabled)')||[])]}
async function show(){if(props.disabled)return;query.value='';open.value=true;place();await nextTick();place();if(props.searchable)searchInput.value?.focus();else (menu.value?.querySelector('.active:not(:disabled)')||items()[0])?.focus()}
function choose(o){if(o.disabled)return;close(true);if(!Object.is(o.value,props.modelValue)){emit('update:modelValue',o.value);emit('change',o.value)}}
function onSearchKey(e){
 if(e.key==='Escape'){e.preventDefault();e.stopPropagation();close(true);return}
 if(e.key==='Tab'){close();return}
 if(e.key==='ArrowDown'){const list=items();if(list.length){e.preventDefault();e.stopPropagation();list[0]?.focus()};return}
 if(e.key==='Enter'){const first=visibleOptions.value.find(o=>!o.disabled);if(first){e.preventDefault();e.stopPropagation();choose(first)}}
}
function key(e){
 if(props.searchable && document.activeElement===searchInput.value)return
 if(e.key==='Escape'&&open.value){e.preventDefault();e.stopPropagation();close(true);return}
 if(e.key==='Tab'){close();return}
 if(!open.value){if(['ArrowDown','ArrowUp','Home','End'].includes(e.key)){e.preventDefault();show()}return}
 const list=items(), i=list.indexOf(document.activeElement)
 let n
 if(e.key==='ArrowDown')n=(i+1)%list.length
 else if(e.key==='ArrowUp'){if(props.searchable&&i===0){e.preventDefault();e.stopPropagation();searchInput.value?.focus();return};n=(i-1+list.length)%list.length}
 else if(e.key==='Home')n=0
 else if(e.key==='End')n=list.length-1
 else if(e.key.length===1&&e.key!==' ')n=list.findIndex(b=>b.textContent.trim().toLowerCase().startsWith(e.key.toLowerCase()))
 else return
 e.preventDefault();e.stopPropagation();list[n]?.focus()
}
function outside(e){if(!trigger.value?.contains(e.target)&&!menu.value?.contains(e.target))close()}
watch(()=>props.disabled,v=>{if(v)close()})
onMounted(()=>{document.addEventListener('pointerdown',outside);window.addEventListener('resize',place);window.addEventListener('scroll',place,true)})
onBeforeUnmount(()=>{document.removeEventListener('pointerdown',outside);window.removeEventListener('resize',place);window.removeEventListener('scroll',place,true)})
</script>
<template>
 <div class="bootstrap-select">
  <button :id="id||uid" ref="trigger" type="button" class="form-select dropdown-toggle bootstrap-select-trigger" :class="{'is-invalid':invalid||(attempted&&missing)}" :disabled="disabled" aria-haspopup="listbox" :aria-expanded="open" :aria-controls="uid+'-menu'" :data-missing="missing" :title="optionName(selected)" :aria-label="optionName(selected) || undefined" :aria-required="required" :aria-invalid="invalid||(attempted&&missing)" @click="open?close():show()" @keydown="key"><span class="bootstrap-select-value">{{selected?.label ?? placeholder ?? '—'}}</span><i class="bi bi-chevron-down bootstrap-select-caret" aria-hidden="true"></i></button>
  <Teleport to="body"><div v-if="open" :id="uid+'-menu'" ref="menu" class="dropdown-menu show bootstrap-select-menu" :class="{'is-searchable':searchable}" role="listbox" :aria-labelledby="id||uid" :style="style" @keydown="key">
   <div v-if="searchable" class="bootstrap-select-search">
    <input ref="searchInput" v-model="query" type="search" class="bootstrap-select-search-input" :placeholder="searchPlaceholder || placeholder" :aria-label="searchPlaceholder || placeholder" autocapitalize="none" autocorrect="off" spellcheck="false" @keydown="onSearchKey">
   </div>
   <div v-if="searchable" class="bootstrap-select-list">
    <button v-for="(o,i) in visibleOptions" :key="i" type="button" class="dropdown-item bootstrap-select-option" :class="{active:Object.is(o.value,modelValue),'has-description':!!o.description}" role="option" :data-value="o.value" :aria-label="optionName(o)" :title="optionName(o)" :aria-selected="Object.is(o.value,modelValue)" :disabled="o.disabled" @click="choose(o)"><span class="bootstrap-select-check" aria-hidden="true"></span><span class="bootstrap-select-text"><span class="bootstrap-select-label">{{o.label}}</span><small v-if="o.description" class="bootstrap-select-desc" :title="o.description">{{formatAddress(o.description)}}</small></span></button>
    <div v-if="!visibleOptions.length" class="bootstrap-select-empty">{{emptyText || '—'}}</div>
   </div>
   <template v-else>
    <button v-for="(o,i) in options" :key="i" type="button" class="dropdown-item bootstrap-select-option" :class="{active:Object.is(o.value,modelValue),'has-description':!!o.description}" role="option" :data-value="o.value" :aria-label="optionName(o)" :title="optionName(o)" :aria-selected="Object.is(o.value,modelValue)" :disabled="o.disabled" @click="choose(o)"><span class="bootstrap-select-check" aria-hidden="true"></span><span class="bootstrap-select-text"><span class="bootstrap-select-label">{{o.label}}</span><small v-if="o.description" class="bootstrap-select-desc" :title="o.description">{{formatAddress(o.description)}}</small></span></button>
   </template>
  </div></Teleport>
 </div>
</template>
<style scoped>
.bootstrap-select{min-width:0;width:100%}
.bootstrap-select-trigger{display:flex;align-items:center;justify-content:space-between;gap:8px;height:32px;min-height:32px;padding:0 8px;background:var(--lt-surface);background-image:none;color:var(--lt-ink);border:1px solid var(--lt-border);border-radius:5px;font-size:13px;line-height:1.2;text-align:left;width:100%}
.bootstrap-select-trigger::after{display:none}
.bootstrap-select-trigger:focus-visible{outline:none;border-color:var(--lt-input-focus-border,var(--bs-primary));box-shadow:0 0 0 3px var(--lt-input-focus-ring,var(--bs-focus-ring-color))}
.bootstrap-select-trigger:disabled{opacity:.55}
.bootstrap-select-trigger.is-invalid{border-color:var(--bs-danger,#dc3545)}
.bootstrap-select-value{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.bootstrap-select-caret{flex:none;color:var(--lt-muted);font-size:11px;line-height:1}
.bootstrap-select-menu{position:fixed;z-index:2000;overflow-y:auto;overflow-x:hidden;min-width:0;margin:0;padding:3px;box-sizing:border-box;background:var(--lt-surface);border:1px solid var(--lt-border);border-radius:5px;box-shadow:none}
.bootstrap-select-menu.is-searchable{display:flex;flex-direction:column;overflow:hidden;padding:0}
.bootstrap-select-search{flex:none;padding:6px;border-bottom:1px solid var(--lt-border);background:var(--lt-surface)}
.bootstrap-select-search-input{display:block;width:100%;height:28px;min-height:28px;padding:2px 8px;border:1px solid var(--lt-border);border-radius:4px;background:var(--lt-surface-soft);color:var(--lt-ink);font-size:12px;line-height:1.2;outline:none}
.bootstrap-select-search-input:focus{border-color:var(--lt-input-focus-border,var(--bs-primary));background:var(--lt-surface)}
.bootstrap-select-search-input::placeholder{color:var(--lt-muted);opacity:.85}
.bootstrap-select-list{flex:1 1 auto;min-height:0;overflow-y:auto;overflow-x:hidden;padding:3px}
.bootstrap-select-empty{padding:10px 8px;font-size:12px;color:var(--lt-muted);text-align:center}
.bootstrap-select-option{display:flex;align-items:center;gap:6px;width:100%;min-height:30px;padding:0 8px;border:0;border-radius:4px;background:transparent;color:var(--lt-ink);font-size:13px;line-height:1.2;text-align:left;white-space:nowrap}
.bootstrap-select-option.has-description{min-height:40px;padding-top:4px;padding-bottom:4px}
.bootstrap-select-option:hover:not(:disabled),.bootstrap-select-option:focus{background:var(--lt-surface-soft);color:var(--lt-ink);outline:none}
.bootstrap-select-option.active{background:var(--lt-brand-soft);color:var(--lt-ink)}
.bootstrap-select-option:focus-visible{outline:1px solid var(--lt-accent-ink);outline-offset:-1px}
.bootstrap-select-option:disabled{opacity:.45;cursor:not-allowed}
.bootstrap-select-check{order:1;flex:0 0 16px;width:16px;text-align:center;font-size:12px;font-weight:700;line-height:1;color:var(--bs-primary)}
.bootstrap-select-option.active .bootstrap-select-check::before{content:'✓'}
.bootstrap-select-text{display:flex;flex-direction:column;justify-content:center;gap:0;flex:1 1 auto;min-width:0}
.bootstrap-select-label{line-height:17px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.bootstrap-select-desc{display:block;font-size:12px;line-height:1.25;color:var(--lt-muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
</style>
