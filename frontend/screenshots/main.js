// Separate entry: never loads App.vue, real configuration, analytics or a Wails backend.
import { installPreviewBridge } from './bridge'
import { createApp, nextTick } from 'vue'
import 'bootstrap/dist/css/bootstrap.min.css'
import 'bootstrap/dist/js/bootstrap.bundle.min.js'
import 'bootstrap-icons/font/bootstrap-icons.css'
import '../src/style.css'
import '../src/styles/app-shell.css'
import '../src/styles/ssh-ui-m1.css'
import '../src/styles/providers-page.css'
import '../src/styles/theme-overrides.css'
import '../src/styles/theme.css'
import i18n from '../src/i18n'
import Preview from './Preview.vue'

const params = new URLSearchParams(location.search)
const locale = params.get('locale')
if (params.get('accent') === 'green') document.documentElement.dataset.accent = 'green'
if (params.get('theme') === 'dark') document.documentElement.dataset.theme = 'dark'
i18n.global.locale.value = ['zh-CN', 'zh-HK', 'zh-TW', 'en', 'ru'].includes(locale) ? locale : 'en'
document.documentElement.lang = i18n.global.locale.value
installPreviewBridge()
createApp(Preview).use(i18n).mount('#app')
await nextTick()
document.documentElement.dataset.screenshotReady = 'true'
