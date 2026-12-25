<template>
  <div class="ann-mgr">
    <div class="ann-head">
      <div>
        <h2 class="ann-title">{{ t('announcement.title') }}</h2>
        <p class="ann-hint">{{ t('announcement.hint') }}</p>
      </div>
      <el-button type="primary" @click="openAdd">+ {{ t('announcement.add') }}</el-button>
    </div>

    <el-table :data="items" v-loading="loading" class="ann-table">
      <el-table-column :label="t('announcement.name')" min-width="220">
        <template #default="{ row }">
          <div class="ann-name-cell">
            <span v-if="row.pinned" class="ann-pin-tag">📌 {{ t('announcement.pinned') }}</span>
            <span class="ann-name">{{ row.title }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="t('announcement.summary')" min-width="280">
        <template #default="{ row }"><span class="ann-summary">{{ row.summary }}</span></template>
      </el-table-column>
      <el-table-column :label="t('common.status')" width="110" align="center">
        <template #default="{ row }">
          <span :class="'gh-badge ' + (row.published ? 'green' : 'gray')">
            {{ row.published ? t('announcement.published') : t('announcement.draft') }}
          </span>
        </template>
      </el-table-column>
      <el-table-column :label="t('announcement.publishedAt')" width="160">
        <template #default="{ row }"><span class="ann-time">{{ formatTime(row.updated_at || row.created_at) }}</span></template>
      </el-table-column>
      <el-table-column :label="t('common.action')" width="350" align="right">
        <template #default="{ row }">
          <el-button size="small" @click="openView(row)">{{ t('common.detail') }}</el-button>
          <el-button size="small" @click="openEdit(row)">{{ t('common.edit') }}</el-button>
          <el-button size="small" @click="toggle(row, 'published')">
            {{ row.published ? t('announcement.unpublish') : t('announcement.publishOn') }}
          </el-button>
          <el-button size="small" @click="toggle(row, 'pinned')">
            {{ row.pinned ? t('announcement.pinOff') : t('announcement.pinOn') }}
          </el-button>
          <el-button size="small" type="danger" plain @click="remove(row)">{{ t('common.delete') }}</el-button>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="!loading && !items.length" class="ann-empty">{{ t('announcement.empty') }}</div>

    <!-- 编辑弹窗：Cherry Markdown 双栏编辑器 -->
    <el-dialog
      v-model="dialog"
      :title="editing ? t('announcement.edit') : t('announcement.add')"
      width="1040px"
      top="5vh"
      destroy-on-close
    >
      <el-form label-width="96px" @submit.prevent>
        <el-form-item :label="t('announcement.name')" required>
          <el-input v-model="form.title" maxlength="120" show-word-limit :placeholder="t('announcement.nameHint')" />
        </el-form-item>
        <el-form-item :label="t('announcement.summary')">
          <el-input v-model="form.summary" maxlength="200" :placeholder="t('announcement.summaryHint')" />
        </el-form-item>
        <el-form-item :label="t('common.status')">
          <div class="ann-switches">
            <el-switch v-model="form.published" :active-text="t('announcement.published')" :inactive-text="t('announcement.draft')" />
            <el-switch v-model="form.pinned" :active-text="t('announcement.pinned')" />
          </div>
        </el-form-item>
        <el-form-item :label="t('announcement.content')" required>
          <MarkdownEditor v-model="form.content" />
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="ann-foot">
          <span class="ann-powered">{{ t('announcement.poweredBy') }}</span>
          <div>
            <el-button @click="dialog = false">{{ t('common.cancel') }}</el-button>
            <el-button type="primary" :loading="saving" @click="submit">{{ t('common.confirm') }}</el-button>
          </div>
        </div>
      </template>
    </el-dialog>

    <!-- 渲染预览弹窗（与访客首页同一套 Cherry 引擎） -->
    <el-dialog v-model="viewDialog" :title="viewItem.title || ''" width="820px" top="6vh">
      <div class="ann-view-meta" v-if="viewItem.created_at">
        {{ t('announcement.publishedAt') }} {{ formatTime(viewItem.created_at) }}
      </div>
      <MarkdownView :content="viewItem.content || ''" />
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted, defineAsyncComponent } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'
import MarkdownView from '../components/MarkdownView.vue'

// 编辑器（CodeMirror + Cherry 核心）按需加载，访客首页不下载编辑器代码
const MarkdownEditor = defineAsyncComponent(() => import('../components/MarkdownEditor.vue'))

const { t } = useI18n()
const items = ref([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const editing = ref(false)
const form = ref({ title: '', summary: '', content: '', pinned: false, published: true })
const viewDialog = ref(false)
const viewItem = ref({})

function formatTime(v) {
  if (!v) return '-'
  const d = new Date(v)
  if (isNaN(d.getTime())) return String(v).slice(0, 16).replace('T', ' ')
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

async function load() {
  loading.value = true
  try {
    const res = await api.listAnnouncements()
    if (res.code === 0) items.value = res.data || []
    else ElMessage.error(res.message || t('common.failed'))
  } catch (e) {
    ElMessage.error(t('common.failed'))
  } finally {
    loading.value = false
  }
}

function openAdd() {
  editing.value = false
  form.value = { title: '', summary: '', content: '', pinned: false, published: true }
  dialog.value = true
}

function openEdit(row) {
  editing.value = true
  form.value = {
    id: row.id,
    title: row.title || '',
    summary: row.summary || '',
    content: row.content || '',
    pinned: !!row.pinned,
    published: !!row.published
  }
  dialog.value = true
}

function openView(row) {
  viewItem.value = row
  viewDialog.value = true
}

async function submit() {
  const f = form.value
  if (!f.title.trim() || !f.content.trim()) {
    ElMessage.warning(t('announcement.name') + ' / ' + t('announcement.content'))
    return
  }
  saving.value = true
  try {
    const payload = {
      title: f.title.trim(),
      summary: f.summary.trim(),
      content: f.content,
      pinned: f.pinned,
      published: f.published
    }
    const res = editing.value
      ? await api.updateAnnouncement(form.value.id, payload)
      : await api.createAnnouncement(payload)
    if (res.code === 0) {
      ElMessage.success(t('common.success'))
      dialog.value = false
      await load()
    } else {
      ElMessage.error(res.message || t('common.failed'))
    }
  } catch (e) {
    ElMessage.error(t('common.failed'))
  } finally {
    saving.value = false
  }
}

async function toggle(row, field) {
  try {
    const res = await api.patchAnnouncement(row.id, { [field]: !row[field] })
    if (res.code === 0) await load()
    else ElMessage.error(res.message || t('common.failed'))
  } catch (e) {
    ElMessage.error(t('common.failed'))
  }
}

async function remove(row) {
  try {
    await ElMessageBox.confirm(
      t('announcement.confirmDelete', { name: row.title }),
      t('common.warning'),
      { type: 'warning' }
    )
  } catch (e) {
    return
  }
  try {
    const res = await api.deleteAnnouncement(row.id)
    if (res.code === 0) {
      ElMessage.success(t('common.success'))
      await load()
    } else {
      ElMessage.error(res.message || t('common.failed'))
    }
  } catch (e) {
    ElMessage.error(t('common.failed'))
  }
}

onMounted(load)
</script>

<style scoped>
.ann-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; margin-bottom: 18px; }
.ann-title { margin: 0 0 6px; font-size: 18px; }
.ann-hint { margin: 0; font-size: 12px; color: var(--gh-text-dim); }
.ann-name-cell { display: flex; align-items: center; gap: 8px; }
.ann-name { font-weight: 700; }
.ann-pin-tag {
  font-size: 11px; padding: 2px 7px; border-radius: 6px; flex: none;
  color: var(--gh-primary); background: rgba(var(--gh-primary-rgb), 0.12);
  border: 1px solid var(--gh-border-strong);
}
.ann-summary { font-size: 12px; color: var(--gh-text-dim); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.ann-time { font-size: 12px; color: var(--gh-text-dim); font-family: 'JetBrains Mono', monospace; }
.ann-switches { display: flex; align-items: center; gap: 24px; }
.ann-empty { margin-top: 16px; text-align: center; padding: 28px; border: 1px dashed var(--gh-border); border-radius: 12px; color: var(--gh-text-dim); font-size: 13px; }
.ann-foot { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.ann-powered { font-size: 11px; color: var(--gh-text-dim); }
.ann-view-meta { font-size: 12px; color: var(--gh-text-dim); margin-bottom: 14px; }
</style>
