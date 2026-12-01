import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
// Omni's design system: the Inter and JetBrains Mono fonts (bundled, so they
// work air-gapped and under the CSP) and the colour tokens main.css maps.
import '@siderolabs/talos-design-system/fonts.css'
import '@siderolabs/talos-design-system/tokens.css'
import './assets/styles/main.css'

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.mount('#app')
