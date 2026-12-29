<template>
  <div class="pm-root">
    <!-- 宝塔面板式工具栏 -->
    <div class="pm-bar">
      <div class="pm-title">
        <span class="pm-heading">{{ mode === 'path' ? '📁 ' + t('projects.aggregationTitle') : mode === 'classic' ? '🌐 ' + t('projects.proxyTitle') : '🗂️ ' + t('projects.title') }}</span>
        <span class="pm-stats">共 {{ sectionList.length }} 项 · 启用 {{ sectionList.filter(x => x.enabled).length }}</span>
      </div>
      <div class="pm-actions">
        <el-input v-model="keyword" size="small" :placeholder="t('projects.search')" clearable style="width:220px" />
        <el-button size="small" @click="load">{{ t('common.refresh') }}</el-button>
        <el-button size="small" @click="reload">{{ t('projects.reload') }}</el-button>
        <el-button size="small" type="primary" @click="openCreate">➕ {{ t('projects.add') }}</el-button>
      </div>
    </div>

    <el-table :data="filtered" size="small" border v-loading="loading" class="pm-table" :key="mode">
      <el-table-column :label="t('projects.name')" min-width="170">
        <template #default="{ row }">
          <div class="pm-name">{{ row.name }}</div>
          <div class="pm-desc" v-if="row.description">{{ row.description }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="t('projects.mode')" width="140">
        <template #default="{ row }">
          <el-tag size="small" :type="row.mode === 'path' ? 'primary' : 'success'">
            {{ MODE_LABELS[row.mode] || row.mode }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="t('projects.entry')" min-width="190">
        <template #default="{ row }"><code>{{ entryText(row) }}</code></template>
      </el-table-column>
      <el-table-column :label="t('projects.backend')" min-width="200">
        <template #default="{ row }">
          <div class="pm-backend" :title="backendText(row)">{{ backendText(row) }}</div>
          <div class="pm-desc" v-if="row.mode === 'classic' && row.backends.length > 1">
            {{ row.backends.length }} 节点 · {{ row.strategy }}
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="t('projects.status')" width="90">
        <template #default="{ row }">
          <el-switch v-model="row.enabled" size="small" @change="toggle(row)" />
        </template>
      </el-table-column>
      <el-table-column :label="t('projects.action')" width="130" fixed="right">
        <template #default="{ row }">
          <el-button size="small" link type="primary" @click="openEdit(row)">{{ t('projects.edit') }}</el-button>
          <el-button size="small" link type="danger" @click="remove(row)">{{ t('projects.delete') }}</el-button>
        </template>
      </el-table-column>
      <template #empty>
        <div class="pm-empty">{{ t('projects.empty') }}</div>
      </template>
    </el-table>

    <!-- 项目编辑抽屉 -->
    <el-drawer v-model="drawer" :title="editing ? t('projects.edit') + ' · ' + draft.name : t('projects.add')" size="640px"
      :close-on-click-modal="false">
      <ProjectEditor v-model="draft" :fixed-mode="mode" />
      <template #footer>
        <el-button @click="drawer = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="submit">{{ t('common.save') }}并热加载</el-button>
      </template>
    </el-drawer>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../../api'
import ProjectEditor from './ProjectEditor.vue'
import { emptyProject, MODE_LABELS, entryText, backendText } from './utils'

const props = defineProps({ mode: { type: String, default: '' } })
const { t } = useI18n()
const list = ref([])
const keyword = ref('')
const loading = ref(false)
const saving = ref(false)
const drawer = ref(false)
const editing = ref(false)
const draft = ref(emptyProject())

const sectionList = computed(() => props.mode ? list.value.filter(p => p.mode === props.mode) : list.value)
const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  if (!q) return sectionList.value
  return sectionList.value.filter(p => [p.name, p.description, p.prefix, ...(p.domains || []), ...(p.backends || []).map(b => b.url)]
    .some(v => String(v || '').toLowerCase().includes(q)))
})

async function load() {
  loading.value = true
  try {
    const res = await api.listProjects()
    if (res.code === 0) list.value = res.data || []
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = false
  draft.value = emptyProject()
  if (props.mode) draft.value.mode = props.mode
  drawer.value = true
}

function openEdit(row) {
  editing.value = true
  draft.value = JSON.parse(JSON.stringify(row))
  drawer.value = true
}

async function submit() {
  saving.value = true
  try {
    const payload = editing.value ? draft.value : { ...draft.value, id: 0 }
    if (props.mode) payload.mode = props.mode
    const res = await api.saveProject(payload)
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success(t('projects.saveReload'))
    drawer.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    saving.value = false
  }
}

async function toggle(row) {
  try {
    const res = await api.setProjectStatus(row.id, row.enabled)
    if (res.code !== 0) {
      row.enabled = !row.enabled
      return ElMessage.error(res.message || t('common.failed'))
    }
    ElMessage.success(row.enabled ? '已启用' : '已停用')
  } catch (e) {
    row.enabled = !row.enabled
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  }
}

async function remove(row) {
  await ElMessageBox.confirm(`删除项目「${row.name}」及其生成的路由/站点配置？`, t('common.warning'), { type: 'warning' })
  try {
    const res = await api.deleteProject(row.id)
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success('已删除')
    await load()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  }
}

async function reload() {
  const res = await api.reloadProjects()
  if (res.code === 0) ElMessage.success('已重载生效')
  else ElMessage.error(res.message || t('common.failed'))
}

onMounted(load)
</script>

<style scoped>
.pm-root { display: flex; flex-direction: column; gap: 12px; }
.pm-bar { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.pm-title { display: flex; align-items: baseline; gap: 12px; }
.pm-heading { font-size: 15px; font-weight: 700; color: var(--gh-text); }
.pm-stats { font-size: 12px; color: var(--gh-text-dim); }
.pm-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.pm-name { font-weight: 600; }
.pm-desc { font-size: 11px; color: var(--gh-text-dim); margin-top: 2px; }
.pm-backend { max-width: 240px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pm-empty { padding: 26px; color: var(--gh-text-dim); }
code { font-family: Consolas, 'Courier New', monospace; font-size: 12px; color: var(--gh-primary); }
</style>
