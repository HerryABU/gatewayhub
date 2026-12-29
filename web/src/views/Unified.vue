<template>
  <div class="uni-root">
    <div class="uni-hero">
      <div>
        <div class="uni-title">{{ t('unified.title') }}</div>
        <div class="uni-sub">{{ t('unified.sub') }}</div>
      </div>
      <el-tag :type="status.enabled ? 'success' : 'info'" effect="dark">
        {{ status.enabled ? t('unified.active') : t('unified.draft') }}
      </el-tag>
    </div>

    <el-tabs v-model="tab" class="uni-tabs">
      <!-- ============ 语法导入翻译 ============ -->
      <el-tab-pane :label="t('unified.importTab')" name="import">
        <div class="uni-bar">
          <span class="uni-label">{{ t('unified.format') }}</span>
          <el-select v-model="format" size="small" style="width: 150px">
            <el-option value="auto" :label="t('unified.auto')" />
            <el-option value="nginx" label="Nginx (nginx.conf)" />
            <el-option value="caddy" label="Caddy (Caddyfile)" />
            <el-option value="traefik" label="Traefik (YAML/TOML/Labels)" />
          </el-select>
          <el-button size="small" @click="fillSample('nginx')">示例 Nginx</el-button>
          <el-button size="small" @click="fillSample('caddy')">示例 Caddy</el-button>
          <el-button size="small" @click="fillSample('traefik')">示例 Traefik</el-button>
          <div class="uni-spacer" />
          <el-button size="small" type="primary" :loading="parsing" @click="doParse">
            {{ t('unified.parse') }}
          </el-button>
          <el-button size="small" type="success" :disabled="!parsed || !parsed.profile" :loading="applying" @click="doApply(false)">
            {{ t('unified.apply') }}
          </el-button>
          <el-button size="small" :disabled="!parsed || !parsed.profile" :loading="applying" @click="doApply(true)">
            {{ t('unified.dryRun') }}
          </el-button>
        </div>

        <el-input v-model="raw" type="textarea" :rows="14" :placeholder="t('unified.inputPlaceholder')"
          class="uni-code" spellcheck="false" />

        <div v-if="parsed" class="uni-result">
          <div class="uni-result-head">
            <span class="uni-section">{{ t('unified.report') }}</span>
            <el-tag size="small" type="primary">{{ parsed.report.detected }}</el-tag>
            <el-tag size="small">站点 {{ parsed.report.sites }}</el-tag>
            <el-tag size="small">规则 {{ parsed.report.rules }}</el-tag>
            <el-tag size="small">上游 {{ parsed.report.upstreams }}</el-tag>
            <el-tag size="small">中间件 {{ parsed.report.middlewares }}</el-tag>
          </div>
          <el-alert v-if="parsed.report.unsupported?.length" type="warning" :closable="false" show-icon class="uni-alert"
            :title="t('unified.unsupported') + '：' + parsed.report.unsupported.join('、')" />
          <el-alert v-if="parsed.report.warnings?.length" type="info" :closable="false" show-icon class="uni-alert"
            :title="t('unified.warnings') + '：' + parsed.report.warnings.join('；')" />
          <div class="uni-section">{{ t('unified.simple') }}</div>
          <pre class="uni-pre">{{ parsed.simple }}</pre>
          <div class="uni-supported" v-if="parsed.report.supported?.length">
            {{ t('unified.supported') }}：{{ parsed.report.supported.join(' · ') }}
          </div>
        </div>
      </el-tab-pane>

      <!-- ============ 傻瓜式配置 ============ -->
      <el-tab-pane :label="t('unified.visualTab')" name="visual">
        <!-- 宝塔面板式双端口分区：聚合端口与反向代理端口物理隔离 -->
        <PortBar />

        <el-card shadow="never" class="uni-section-card">
          <template #header>
            <span class="uni-section-title">📁 {{ t('projects.aggregationTitle') }} · {{ t('projects.aggregationDesc') }}</span>
          </template>
          <ProjectManager mode="path" />
        </el-card>

        <el-card shadow="never" class="uni-section-card">
          <template #header>
            <span class="uni-section-title">🌐 {{ t('projects.proxyTitle') }} · {{ t('projects.proxyDesc') }}</span>
          </template>
          <ProjectManager mode="classic" />
        </el-card>

        <el-collapse class="uni-advanced" style="margin-top:18px">
          <el-collapse-item title="高级：统一配置 JSON 与语法导入记录（可选）" name="raw">
            <div class="uni-bar">
              <el-button size="small" type="primary" plain @click="loadProfile">{{ t('common.refresh') }}</el-button>
              <el-button size="small" type="danger" plain :disabled="!status.enabled" @click="doDeactivate">
                {{ t('unified.deactivate') }}
              </el-button>
              <div class="uni-spacer" />
              <span class="uni-hint">{{ t('unified.cliHint') }}</span>
            </div>

            <div v-if="!profile || !profile.sites?.length" class="uni-empty">{{ t('unified.noProfile') }}</div>
            <template v-else>
              <div class="uni-section">{{ t('unified.simple') }}</div>
              <pre class="uni-pre">{{ summary }}</pre>

              <div class="uni-section">站点与规则</div>
              <div v-for="(site, si) in profile.sites" :key="si" class="uni-card">
                <div class="uni-card-head">
                  <b>{{ site.name || `站点 ${si + 1}` }}</b>
                  <span class="uni-dim">监听 {{ site.listen || '继承网关端口' }} · 域名 {{ site.hosts?.length ? site.hosts.join(', ') : '任意域名' }}</span>
                </div>
                <el-table :data="site.rules || []" size="small" border>
                  <el-table-column label="匹配" width="200">
                    <template #default="{ row }">{{ row.match?.type || 'prefix' }} {{ row.match?.path || '/' }}</template>
                  </el-table-column>
                  <el-table-column label="动作" width="110">
                    <template #default="{ row }">
                      <el-tag size="small" :type="row.action === 'proxy' ? 'primary' : 'warning'">{{ row.action }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="目标" min-width="220">
                    <template #default="{ row }">
                      {{ row.upstream || row.target || row.redirect?.url || row.root || `HTTP ${row.status || ''}` }}
                    </template>
                  </el-table-column>
                  <el-table-column label="中间件" width="180">
                    <template #default="{ row }">{{ (row.middlewares || []).join(', ') || '-' }}</template>
                  </el-table-column>
                </el-table>
              </div>

              <div class="uni-section">编辑傻瓜式 JSON 并应用</div>
              <el-input v-model="profileJson" type="textarea" :rows="12" class="uni-code" spellcheck="false" />
              <div style="margin-top: 10px">
                <el-button size="small" type="success" :loading="applying" @click="saveProfileJson">保存并热加载</el-button>
              </div>
            </template>

            <div class="uni-section">{{ t('unified.saved') }}</div>
            <el-table :data="saved" size="small" border>
              <el-table-column prop="id" label="ID" width="70" />
              <el-table-column prop="name" label="名称" min-width="180" />
              <el-table-column prop="source_format" label="来源" width="110" />
              <el-table-column label="状态" width="100">
                <template #default="{ row }">
                  <el-tag size="small" :type="row.enabled ? 'success' : 'info'">
                    {{ row.enabled ? t('unified.active') : t('unified.draft') }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="updated_at" label="更新时间" width="170" />
              <el-table-column label="操作" width="110">
                <template #default="{ row }">
                  <el-button size="small" link type="primary" :disabled="row.enabled" @click="activate(row.id)">
                    {{ t('unified.activate') }}
                  </el-button>
                </template>
              </el-table-column>
            </el-table>
          </el-collapse-item>
        </el-collapse>
      </el-tab-pane>

      <!-- ============ 导出与状态 ============ -->
      <el-tab-pane :label="t('unified.exportTab')" name="export">
        <div class="uni-bar">
          <span class="uni-label">{{ t('unified.exportFormat') }}</span>
          <el-select v-model="exportFormat" size="small" style="width: 170px">
            <el-option value="nginx" label="nginx.conf" />
            <el-option value="caddy" label="Caddyfile" />
            <el-option value="traefik" label="Traefik YAML" />
            <el-option value="simple" label="Simple YAML" />
            <el-option value="json" label="JSON" />
          </el-select>
          <el-button size="small" type="primary" @click="doExport">{{ t('unified.export') }}</el-button>
          <div class="uni-spacer" />
          <el-button size="small" @click="copyExport">复制</el-button>
          <el-button size="small" @click="downloadExport">下载</el-button>
          <el-button size="small" @click="loadStatus">{{ t('common.refresh') }}</el-button>
        </div>
        <pre class="uni-pre uni-export">{{ exported || '点击「导出预览」生成目标语法' }}</pre>

        <div class="uni-section">{{ t('unified.status') }}</div>
        <div class="uni-stat-row">
          <span>请求 {{ status.requests || 0 }}</span>
          <span>错误 {{ status.errors || 0 }}</span>
          <span>热加载 {{ status.reloads || 0 }}</span>
          <span>配置 {{ status.profile || '-' }}</span>
        </div>
        <el-table :data="status.upstreams || []" size="small" border>
          <el-table-column prop="name" label="上游" width="160" />
          <el-table-column prop="strategy" label="策略" width="120" />
          <el-table-column label="节点" min-width="220">
            <template #default="{ row }">
              <div v-for="(s, i) in row.servers" :key="i" class="uni-srv">
                <el-tag size="small" :type="s.down || s.unhealthy ? 'danger' : 'success'">
                  {{ s.down || s.unhealthy ? 'DOWN' : 'UP' }}
                </el-tag>
                {{ s.url }} · 命中 {{ s.hits }} · 并发 {{ s.active }}
              </div>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'
import ProjectManager from './projects/ProjectManager.vue'
import PortBar from './projects/PortBar.vue'

const { t } = useI18n()
const tab = ref('import')
const format = ref('auto')
const exportFormat = ref('nginx')
const raw = ref('')
const parsed = ref(null)
const parsing = ref(false)
const applying = ref(false)
const status = ref({})
const profile = ref(null)
const summary = ref('')
const profileJson = ref('')
const saved = ref([])
const exported = ref('')

const samples = {
  nginx: `http {
  upstream app_pool {
    least_conn;
    server 127.0.0.1:9001 weight=3 max_fails=2 fail_timeout=10s;
    server 127.0.0.1:9002 backup;
    keepalive 32;
  }
  limit_req_zone $binary_remote_addr zone=api:10m rate=10r/s;
  server {
    listen 8080;
    server_name app.example.com;
    client_max_body_size 10m;
    gzip on;
    location /api/ {
      limit_req zone=api burst=20 nodelay;
      proxy_pass http://app_pool;
      proxy_set_header X-Real-IP $remote_addr;
      add_header X-Gateway GatewayHub always;
    }
    location / {
      root /var/www/app;
      try_files $uri $uri/ /index.html;
    }
  }
}`,
  caddy: `app.example.com:8080 {
  root * /var/www/app
  encode gzip
  handle_path /api/* {
    reverse_proxy 127.0.0.1:9001 127.0.0.1:9002 {
      lb_policy least_conn
      health_uri /health
    }
  }
  handle {
    file_server
  }
  request_body {
    max_size 10MB
  }
}`,
  traefik: `entryPoints:
  web:
    address: ":8080"
http:
  routers:
    app-api:
      entryPoints: [web]
      rule: "Host(\`app.example.com\`) && PathPrefix(\`/api\`)"
      middlewares: [api-ratelimit]
      service: app-pool
  services:
    app-pool:
      loadBalancer:
        servers:
          - url: "http://127.0.0.1:9001"
            weight: 3
          - url: "http://127.0.0.1:9002"
        healthCheck:
          path: /health
          interval: 10s
  middlewares:
    api-ratelimit:
      rateLimit:
        average: 10
        burst: 20`
}

function fillSample(kind) {
  format.value = kind
  raw.value = samples[kind]
  parsed.value = null
}

async function doParse() {
  if (!raw.value.trim()) return ElMessage.warning('请先粘贴配置内容')
  parsing.value = true
  try {
    const res = await api.unifiedParse({ format: format.value, content: raw.value })
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    parsed.value = res.data
    ElMessage.success('翻译完成：' + res.data.report.sites + ' 个站点')
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    parsing.value = false
  }
}

async function doApply(dryRun = false) {
  if (!parsed.value?.profile) return
  applying.value = true
  try {
    const res = await api.unifiedApply({
      format: parsed.value.report.format,
      content: raw.value,
      name: parsed.value.profile.name,
      dry_run: dryRun
    })
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success(dryRun ? '预览通过' : '已应用并热加载')
    await loadProfile()
    await loadStatus()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    applying.value = false
  }
}

async function loadProfile() {
  try {
    const res = await api.unifiedProfile()
    if (res.code === 0) {
      profile.value = res.data.profile
      summary.value = res.data.summary || ''
      profileJson.value = JSON.stringify(res.data.profile || {}, null, 2)
    }
    const list = await api.unifiedList()
    if (list.code === 0) saved.value = list.data || []
  } catch (e) {}
}

async function saveProfileJson() {
  let obj
  try { obj = JSON.parse(profileJson.value) } catch (e) { return ElMessage.error('JSON 格式错误：' + e.message) }
  applying.value = true
  try {
    const res = await api.unifiedApply({ profile: obj })
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success('已保存并热加载')
    await loadProfile()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    applying.value = false
  }
}

async function doDeactivate() {
  await ElMessageBox.confirm('停用后请求将回落 GatewayHub 原生路由，继续？', t('common.warning'), { type: 'warning' })
  const res = await api.unifiedDeactivate()
  if (res.code === 0) {
    ElMessage.success('已停用')
    await loadProfile()
    await loadStatus()
  } else ElMessage.error(res.message || t('common.failed'))
}

async function activate(id) {
  const res = await api.unifiedActivate(id)
  if (res.code === 0) {
    ElMessage.success('已启用')
    await loadProfile()
    await loadStatus()
  } else ElMessage.error(res.message || t('common.failed'))
}

async function doExport() {
  try {
    const res = await api.unifiedExport(exportFormat.value)
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    exported.value = res.data?.content || ''
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  }
}

function copyExport() {
  if (!exported.value) return
  navigator.clipboard?.writeText(exported.value).then(() => ElMessage.success('已复制'))
}

function downloadExport() {
  if (!exported.value) return
  const ext = { nginx: 'conf', caddy: 'Caddyfile', traefik: 'yaml', simple: 'yaml', json: 'json' }[exportFormat.value] || 'txt'
  const blob = new Blob([exported.value], { type: 'text/plain;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `gatewayhub.${ext}`
  a.click()
  URL.revokeObjectURL(a.href)
}

async function loadStatus() {
  try {
    const res = await api.unifiedStatus()
    if (res.code === 0) status.value = res.data || {}
  } catch (e) {}
}

onMounted(() => { loadProfile(); loadStatus() })
</script>

<style scoped>
.uni-root { display: flex; flex-direction: column; gap: 14px; }
.uni-hero { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.uni-title { font-size: 17px; font-weight: 700; color: var(--gh-primary); }
.uni-sub { font-size: 12px; color: var(--gh-text-dim); margin-top: 4px; }
.uni-bar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; }
.uni-spacer { flex: 1; }
.uni-label { font-size: 13px; color: var(--gh-text-dim); }
.uni-hint { font-size: 11px; color: var(--gh-text-dim); }
.uni-code :deep(textarea) { font-family: Consolas, 'Courier New', monospace; font-size: 12px; line-height: 1.55; }
.uni-result { margin-top: 14px; }
.uni-result-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 10px; }
.uni-section { font-size: 14px; font-weight: 600; margin: 14px 0 8px; color: var(--gh-text); }
.uni-pre { background: var(--gh-panel); border: 1px solid var(--gh-border); border-radius: 8px;
  padding: 12px; font-family: Consolas, 'Courier New', monospace; font-size: 12px; line-height: 1.6;
  white-space: pre-wrap; word-break: break-all; max-height: 340px; overflow: auto; margin: 0; }
.uni-export { max-height: 420px; }
.uni-alert { margin-bottom: 8px; }
.uni-supported { margin-top: 8px; font-size: 12px; color: var(--gh-text-dim); }
.uni-empty { padding: 32px; text-align: center; color: var(--gh-text-dim); border: 1px dashed var(--gh-border); border-radius: 10px; }
.uni-card { border: 1px solid var(--gh-border); border-radius: 10px; padding: 12px; margin-bottom: 10px; background: var(--gh-panel); }
.uni-card-head { display: flex; gap: 12px; align-items: baseline; margin-bottom: 10px; }
.uni-dim { font-size: 12px; color: var(--gh-text-dim); }
.uni-stat-row { display: flex; gap: 20px; font-size: 13px; margin-bottom: 10px; color: var(--gh-text-dim); }
.uni-srv { display: flex; align-items: center; gap: 6px; font-size: 12px; margin: 2px 0; }
.uni-section-card { margin-top: 14px; }
.uni-section-title { font-weight: 600; font-size: 13px; }
</style>
