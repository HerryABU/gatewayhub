<template>
  <div ref="host" class="gh-md-editor"></div>
</template>

<script setup>
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Cherry from 'cherry-markdown/dist/cherry-markdown.core.esm.js'
import 'cherry-markdown/dist/cherry-markdown.min.css'
import { theme } from '../theme'

const { locale } = useI18n()

const props = defineProps({
  modelValue: { type: String, default: '' }
})
const emit = defineEmits(['update:modelValue'])

const host = ref(null)
let cherry = null
let syncing = false

function buildOptions() {
  const dark = theme.value === 'dark'
  return {
    el: host.value,
    value: props.modelValue || '',
    locale: locale.value === 'en-US' ? 'en_US' : 'zh_CN',
    nameSpace: 'gatewayhub-announcement',
    themeSettings: {
      mainTheme: dark ? 'dark' : 'default',
      codeBlockTheme: dark ? 'dark' : 'light'
    },
    engine: {
      global: {
        // 公告只允许 Markdown，不开放原始 HTML，避免管理员粘贴脚本造成 XSS
        htmlBlackList: '*',
        classicBr: false
      },
      syntax: {
        link: { target: '_blank', rel: 'nofollow' },
        autoLink: { target: '_blank', rel: 'nofollow' },
        codeBlock: { lineNumber: true, copyCode: true }
      }
    },
    editor: {
      height: '420px',
      defaultModel: 'edit&preview',
      convertWhenPaste: true
    },
    toolbars: {
      showToolbar: true,
      toolbar: [
        'bold', 'italic', 'strikethrough', '|',
        'header', 'h1', 'h2', 'h3', '|',
        'list', 'ol', 'checklist', 'quote', '|',
        'link', 'image', 'table', 'code', 'hr', '|',
        'toc', 'togglePreview', 'fullScreen'
      ],
      bubble: false,
      float: false
    },
    callback: {
      afterChange: (text) => {
        if (syncing) return
        emit('update:modelValue', text)
      }
    }
  }
}

onMounted(() => {
  if (!host.value) return
  cherry = new Cherry(buildOptions())
})

onBeforeUnmount(() => {
  if (cherry) {
    cherry.destroy()
    cherry = null
  }
})

watch(
  () => props.modelValue,
  (val) => {
    if (!cherry || syncing) return
    if (cherry.getValue() !== (val || '')) {
      syncing = true
      cherry.setValue(val || '')
      syncing = false
    }
  }
)

watch(theme, (val) => {
  if (cherry) cherry.setTheme(val === 'dark' ? 'dark' : 'default')
})

watch(locale, (val) => {
  if (cherry) cherry.setLocale(val === 'en' ? 'en_US' : 'zh_CN')
})
</script>

<style scoped>
.gh-md-editor {
  width: 100%;
  border: 1px solid var(--gh-border);
  border-radius: 10px;
  overflow: hidden;
}
.gh-md-editor :deep(.cherry) {
  border: none;
}
</style>
