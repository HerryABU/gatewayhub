<template>
  <div class="cherry-markdown gh-md-view" :class="dark ? 'theme__dark' : 'theme__default'" v-html="html" />
</template>

<script setup>
import { computed } from 'vue'
import CherryEngine from 'cherry-markdown/dist/cherry-markdown.engine.core.esm.js'
import DOMPurify from 'dompurify'
import 'cherry-markdown/dist/cherry-markdown.min.css'
import { theme } from '../theme'

const props = defineProps({
  content: { type: String, default: '' }
})

// 仅渲染引擎（不含 CodeMirror 编辑器），访客页零额外编辑开销。
// htmlBlackList='*' 禁用公告里的原始 HTML 标签，再经 DOMPurify 二次净化，双保险防 XSS。
const engine = new CherryEngine({
  engine: {
    global: {
      htmlBlackList: '*',
      classicBr: false
    },
    syntax: {
      link: { target: '_blank', rel: 'nofollow' },
      autoLink: { target: '_blank', rel: 'nofollow' },
      codeBlock: { lineNumber: true, copyCode: true }
    }
  }
})

const html = computed(() => {
  const rendered = engine.makeHtml(props.content || '')
  return DOMPurify.sanitize(typeof rendered === 'string' ? rendered : '', {
    ADD_ATTR: ['target', 'rel']
  })
})
const dark = computed(() => theme.value === 'dark')
</script>

<style scoped>
.gh-md-view {
  background: transparent !important;
  color: var(--gh-text);
  font-size: 14px;
  line-height: 1.8;
  word-break: break-word;
}
.gh-md-view :deep(h1),
.gh-md-view :deep(h2),
.gh-md-view :deep(h3),
.gh-md-view :deep(h4) {
  color: var(--gh-text);
  margin: 1.1em 0 0.55em;
}
.gh-md-view :deep(a) {
  color: var(--gh-primary);
}
.gh-md-view :deep(code) {
  border-radius: 4px;
}
.gh-md-view :deep(pre) {
  border: 1px solid var(--gh-border);
  border-radius: 10px;
  overflow-x: auto;
}
.gh-md-view :deep(table) {
  border-color: var(--gh-border);
}
.gh-md-view :deep(blockquote) {
  border-left: 3px solid var(--gh-primary);
  padding-left: 12px;
  margin-left: 0;
  color: var(--gh-text-dim);
}
</style>
