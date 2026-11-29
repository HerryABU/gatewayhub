<template>
  <div>
    <div class="gh-grid gh-grid-4">
      <div class="gh-panel gh-stat">
        <div class="gh-num">{{ fmt(summary.total) }}</div>
        <div class="gh-stat-label">{{ t('logs.totalReq') }}</div>
      </div>
      <div class="gh-panel gh-stat">
        <div class="gh-num" :class="{ 'is-danger': summary.attacks > 0 }">{{ fmt(summary.attacks) }}</div>
        <div class="gh-stat-label">{{ t('logs.attacks') }}</div>
      </div>
      <div class="gh-panel gh-stat">
        <div class="gh-num" :class="{ 'is-warn': summary.leaks > 0 }">{{ fmt(summary.leaks) }}</div>
        <div class="gh-stat-label">{{ t('logs.leaks') }}</div>
      </div>
      <div class="gh-panel gh-stat">
        <div class="gh-num">{{ humanSize(summary.bytes) }}</div>
        <div class="gh-stat-label">{{ t('logs.traffic') }}</div>
      </div>
    </div>

    <el-card class="gh-panel" shadow="never" style="margin-top:16px">
      <template #header>
        <div class="panel-head wrap">
          <span class="gh-title">{{ t('logs.title') }}</span>
          <div class="filters">
            <el-select v-model="filters.route" clearable :placeholder="t('logs.allRoutes')" size="small" style="width:130px" @change="reload">
              <el-option v-for="r in routeOptions" :key="r" :label="'/' + r" :value="r" />
            </el-select>
            <el-select v-model="filters.threat" clearable :placeholder="t('logs.allThreat')" size="small" style="width:120px" @change="reload">
              <el-option :label="t('logs.threatAttack')" value="攻击" />
              <el-option :label="t('logs.threatSuspic')" value="可疑" />
              <el-option :label="t('logs.threatNone')" value="none" />
            </el-select>
            <el-select v-model="filters.os" clearable :placeholder="t('logs.allOS')" size="small" style="width:110px" @change="reload">
              <el-option v-for="f in facets.os" :key="f.value" :label="f.value + ' (' + f.count + ')'" :value="f.value" />
            </el-select>
            <el-select v-model="filters.browser" clearable :placeholder="t('logs.allBrowser')" size="small" style="width:120px" @change="reload">
              <el-option v-for="f in facets.browser" :key="f.value" :label="f.value + ' (' + f.count + ')'" :value="f.value" />
            </el-select>
            <el-select v-model="filters.device" clearable :placeholder="t('logs.allDevice')" size="small" style="width:100px" @change="reload">
              <el-option v-for="f in facets.device" :key="f.value" :label="f.value" :value="f.value" />
            </el-select>
            <el-checkbox v-model="filters.leakOnly" size="small" @change="reload">{{ t('logs.leakOnly') }}</el-checkbox>
            <el-button size="small" @click="reload">{{ t('common.refresh') }}</el-button>
          </div>
        </div>
      </template>

      <el-table :data="rows" v-loading="loading" size="small" empty-text="—">
        <el-table-column :label="t('logs.time')" width="150">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column :label="t('route.prefix')" width="100">
          <template #default="{ row }"><span class="gh-tag">/{{ row.route_prefix }}</span></template>
        </el-table-column>
        <el-table-column prop="request_path" :label="t('logs.path')" min-width="180" show-overflow-tooltip />
        <el-table-column :label="t('logs.status')" width="70" align="center">
          <template #default="{ row }">
            <span :class="statusClass(row.status_code)">{{ row.status_code }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('logs.client')" width="130">
          <template #default="{ row }">
            <div class="mono">{{ row.client_ip }}</div>
            <div class="gh-dim small">{{ [row.country, row.province, row.city].filter(Boolean).join(' ') || '-' }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('logs.fingerprint')" min-width="170">
          <template #default="{ row }">
            <div class="mono small">{{ [row.os, row.os_ver].filter(Boolean).join(' ') || '-' }}</div>
            <div class="gh-dim small">{{ [row.browser, row.br_ver].filter(Boolean).join(' ') || '-' }} · {{ row.device || '-' }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('logs.traffic')" width="90" align="right">
          <template #default="{ row }">{{ humanSize(row.bytes_out) }}</template>
        </el-table-column>
        <el-table-column :label="t('logs.threat')" width="130">
          <template #default="{ row }">
            <template v-if="row.threat_level">
              <el-tag :type="row.threat_level === '攻击' ? 'danger' : 'warning'" size="small" effect="dark">
                {{ row.threat_level }}
              </el-tag>
              <div class="gh-dim small">{{ row.threat_type }} · {{ row.threat_score }}</div>
            </template>
            <span v-else class="gh-dim">—</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('logs.leak')" width="120">
          <template #default="{ row }">
            <template v-if="row.leak_kind">
              <el-tag :type="row.leak_action === 'block' ? 'danger' : 'info'" size="small">
                {{ row.leak_action === 'block' ? t('logs.blocked') : t('logs.logged') }}
              </el-tag>
              <div class="gh-dim small">{{ row.leak_kind }}</div>
            </template>
            <span v-else class="gh-dim">—</span>
          </template>
        </el-table-column>
      </el-table>

      <div class="pager">
        <el-pagination
          v-model:current-page="page"
          :page-size="pageSize"
          :total="total"
          layout="total, prev, pager, next"
          small
          @current-change="loadRows"
        />
      </div>
    </el-card>
  </div>
</template>

<script setup>
import { reactive, ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'

const { t } = useI18n()
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 50
const loading = ref(false)
const summary = reactive({ total: 0, attacks: 0, leaks: 0, bytes: 0 })
const facets = reactive({ os: [], browser: [], device: [], threat: [] })
const routeOptions = ref([])
const filters = reactive({ route: '', threat: '', os: '', browser: '', device: '', leakOnly: false })

const fmt = (n) => (n || 0).toLocaleString()
const fmtTime = (ts) => {
  if (!ts) return '-'
  const d = new Date(ts)
  return d.toLocaleString('zh-CN', { hour12: false })
}
const humanSize = (b) => {
  const n = Number(b) || 0
  if (n < 1024) return n + ' B'
  if (n < 1048576) return (n / 1024).toFixed(1) + ' KB'
  if (n < 1073741824) return (n / 1048576).toFixed(1) + ' MB'
  return (n / 1073741824).toFixed(2) + ' GB'
}
const statusClass = (s) => (s >= 500 ? 'st-err' : s >= 400 ? 'st-warn' : 'st-ok')

async function loadRows() {
  loading.value = true
  try {
    const params = { page: page.value, page_size: pageSize }
    if (filters.route) params.route = filters.route
    if (filters.threat) params.threat = filters.threat
    if (filters.os) params.os = filters.os
    if (filters.browser) params.browser = filters.browser
    if (filters.device) params.device = filters.device
    if (filters.leakOnly) params.leak = '1'
    const r = await api.listLogs(params)
    if (r && r.code === 0) {
      rows.value = r.data.items || []
      total.value = r.data.total || 0
    }
  } finally {
    loading.value = false
  }
}

async function loadStats() {
  const [s, f] = await Promise.all([api.logSummary(), api.logFacets()])
  if (s && s.code === 0) Object.assign(summary, s.data)
  if (f && f.code === 0) Object.assign(facets, f.data)
}

async function loadRoutes() {
  try {
    const r = await api.listRoutes()
    if (r && r.code === 0) routeOptions.value = (r.data || []).map((x) => x.prefix)
  } catch (e) {}
}

function reload() {
  page.value = 1
  loadRows()
}

onMounted(() => {
  loadStats()
  loadRoutes()
  loadRows()
})
</script>

<style scoped>
.panel-head.wrap {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.filters {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.mono {
  font-family: var(--font-mono, monospace);
}
.small {
  font-size: 12px;
}
.pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}
.st-ok { color: var(--gh-text-dim); }
.st-warn { color: #e6a23c; font-weight: 500; }
.st-err { color: #f56c6c; font-weight: 500; }
.is-danger { color: #f56c6c; }
.is-warn { color: #e6a23c; }
</style>
