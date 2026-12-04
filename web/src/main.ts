import { createApp } from 'vue'
import Antd from 'ant-design-vue'
import { createPinia } from 'pinia'
import dayjs from 'dayjs'
import 'dayjs/locale/zh-cn'
import App from './App.vue'
import router from './router'
import i18n from './composables/useI18n'
import 'ant-design-vue/dist/reset.css'
import './assets/styles/global.less'

// 日期组件中文化（ant-design-vue 4 依赖 dayjs locale——缺此项
// a-range-picker 等日期控件显示英文月份/星期·与 zh_CN 环境不一致）
dayjs.locale('zh-cn')

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.use(i18n)
app.use(Antd)
app.mount('#app')
