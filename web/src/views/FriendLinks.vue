<template>
  <div class="link-manager">
    <div class="lm-head">
      <div>
        <h2 class="lm-title">{{ t('nav.friendLinks') }}</h2>
        <p class="lm-hint">{{ t('linkmgr.hint') }}</p>
      </div>
      <div class="lm-actions">
        <span class="lm-summary" v-if="checked">
          {{ t('linkmgr.total') }} <b>{{ links.length }}</b>
          · <span class="ok">{{ t('linkmgr.up') }} {{ stat.up }}</span>
          · <span :class="{ bad: stat.down > 0 }">{{ t('linkmgr.down') }} {{ stat.down }}</span>
        </span>
        <el-button :loading="checking" @click="checkAll">{{ t('linkmgr.check') }}</el-button>
        <el-button type="primary" @click="openAdd">+ {{ t('linkmgr.add') }}</el-button>
      </div>
    </div>

    <el-table :data="links" v-loading="loading" class="lm-table">
      <el-table-column :label="t('linkmgr.name')" width="180">
        <template #default="{ row }">
          <span class="lm-name">{{ row.name }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('linkmgr.url')" min-width="280">
        <template #default="{ row }">
          <a class="lm-url" :href="row.url" target="_blank" rel="noopener noreferrer">{{ row.url }} ↗</a>
        </template>
      </el-table-column>
      <el-table-column :label="t('linkmgr.desc')" min-width="220">
        <template #default="{ row }"><span class="lm-desc">{{ row.description }}</span></template>
      </el-table-column>
      <el-table-column :label="t('linkmgr.reachability')" width="130" align="center">
        <template #default="{ row }">
          <template v-if="probeOf(row)">
            <span class="lm-dot" :class="probeOf(row).ok ? 'up' : 'down'"></span>
            <span :class="probeOf(row).ok ? 'lm-up-txt' : 'lm-down-txt'">
              {{ probeOf(row).ok ? t('linkmgr.reachable') : t('linkmgr.unreachable') }}
            </span>
            <div class="gh-dim lm-lat">
              {{ probeOf(row).ok ? probeOf(row).latency_ms + ' ms' : (probeOf(row).error || '-') }}
              <span v-if="probeModeText(probeOf(row).probe_mode)" class="lm-proxy"> · {{ probeModeText(probeOf(row).probe_mode) }}</span>
              <span v-if="probeOf(row).via_proxy" class="lm-proxy"> · {{ t('linkmgr.viaProxy') }}</span>
            </div>
          </template>
          <span v-else class="gh-dim">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('linkmgr.cert')" width="170">
        <template #default="{ row }">
          <template v-if="probeOf(row) && probeOf(row).has_cert">
            <!-- 证书校验失败（自签/过期/域名不符）时优先显示警告，
                 即便我们仍通过 peekCert 读到了元数据——不可用才是关键信息。 -->
            <span v-if="probeOf(row).cert_error" class="lm-cert cert-danger" :title="probeOf(row).cert_error">
              {{ t('linkmgr.certInvalid') }}
            </span>
            <span v-else class="lm-cert" :class="certClass(probeOf(row).cert_days)">
              {{ t('linkmgr.certValidUntil') }} {{ probeOf(row).cert_expiry }}
            </span>
            <div class="gh-dim lm-lat">
              {{ certDaysText(probeOf(row).cert_days) }}
              <span v-if="probeOf(row).cert_issuer"> · {{ probeOf(row).cert_issuer }}</span>
            </div>
          </template>
          <template v-else-if="probeOf(row) && probeOf(row).cert_error">
            <span class="lm-cert cert-danger">{{ t('linkmgr.certInvalid') }}</span>
            <div class="gh-dim lm-lat" :title="probeOf(row).cert_error">
              {{ probeOf(row).cert_expiry ? (t('linkmgr.certValidUntil') + ' ' + probeOf(row).cert_expiry) : '' }}
              {{ probeOf(row).cert_error.slice(0, 40) }}
            </div>
          </template>
          <template v-else-if="probeOf(row) && !probeOf(row).tls">
            <span class="gh-dim lm-lat">{{ t('linkmgr.noTLS') }}</span>
          </template>
          <span v-else class="gh-dim">—</span>
        </template>
      </el-table-column>
      <el-table-column width="140" align="right">
        <template #default="{ row }">
          <el-button size="small" @click="openEdit(row)">{{ t('common.edit') }}</el-button>
          <el-button size="small" type="danger" plain @click="remove(row)">{{ t('common.delete') }}</el-button>
        </template>
      </el-table-column>
    </el-table>
    <div v-if="!loading && !links.length" class="lm-empty">{{ t('linkmgr.empty') }}</div>

    <el-dialog v-model="dialog" :title="editing ? t('linkmgr.edit') : t('linkmgr.add')" width="480px">
      <el-form label-width="80px" @submit.prevent>
        <el-form-item :label="t('linkmgr.name')">
          <el-input v-model="form.name" maxlength="40" :placeholder="t('linkmgr.nameHint')" />
        </el-form-item>
        <el-form-item :label="t('linkmgr.url')">
          <el-input v-model="form.url" :placeholder="t('linkmgr.urlHint')" />
        </el-form-item>
        <el-form-item :label="t('linkmgr.desc')">
          <el-input v-model="form.description" maxlength="120" :placeholder="t('linkmgr.descHint')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="submit">{{ t('common.confirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const { t } = useI18n()
const links = ref([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const editing = ref(false)
const form = ref({ id: '', name: '', url: '', description: '' })
// 连通性探测：按友链 id 存结果；checked 表示至少探测过一次。
const checking = ref(false)
const checked = ref(false)
const probes = ref({})
const stat = ref({ up: 0, down: 0 })

const probeOf = (row) => probes.value[row.id]

// 证书到期高亮：<7 天或已过期=红，<30 天=黄，其余正常。
function certClass(days) {
  if (typeof days !== 'number') return ''
  if (days <= 7) return 'cert-danger'
  if (days <= 30) return 'cert-warn'
  return 'cert-ok'
}
function certDaysText(days) {
  if (typeof days !== 'number') return '-'
  if (days < 0) return t('linkmgr.certExpired')
  if (days === 0) return t('linkmgr.certToday')
  return t('linkmgr.certDaysLeft', { n: days })
}
// 代理状态已有单独标记，这里只显示换头重试成功的档位。
function probeModeText(mode) {
  if (mode === 'browser') return t('linkmgr.viaBrowser')
  if (mode === 'light') return t('linkmgr.viaLight')
  return ''
}

async function checkAll() {
  if (!links.value.length) {
    ElMessage.info(t('linkmgr.empty'))
    return
  }
  checking.value = true
  try {
    const res = await api.checkFriendLinks()
    if (res.code === 0) {
      const map = {}
      for (const it of res.data.items || []) map[it.id] = it
      probes.value = map
      stat.value = { up: res.data.up || 0, down: res.data.down || 0 }
      checked.value = true
    } else {
      ElMessage.error(res.message || t('common.failed'))
    }
  } catch (e) {
    ElMessage.error(t('common.failed'))
  } finally {
    checking.value = false
  }
}

async function load() {
  loading.value = true
  try {
    const res = await api.listFriendLinks()
    if (res.code === 0) links.value = res.data || []
  } catch (e) {
    ElMessage.error(t('common.failed'))
  } finally {
    loading.value = false
  }
}

function openAdd() {
  editing.value = false
  form.value = { id: '', name: '', url: '', description: '' }
  dialog.value = true
}
function openEdit(row) {
  editing.value = true
  form.value = { id: row.id, name: row.name, url: row.url, description: row.description || '' }
  dialog.value = true
}

async function submit() {
  saving.value = true
  try {
    const payload = { name: form.value.name, url: form.value.url, description: form.value.description }
    const res = editing.value
      ? await api.updateFriendLink(form.value.id, payload)
      : await api.createFriendLink(payload)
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

async function remove(row) {
  try {
    await ElMessageBox.confirm(t('linkmgr.deleteConfirm'), t('common.warning'), { type: 'warning' })
  } catch (e) {
    return
  }
  try {
    const res = await api.deleteFriendLink(row.id)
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
.link-manager { padding: 4px 0; }
.lm-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.lm-summary { font-size: 12px; color: var(--gh-text-dim); }
.lm-summary b { color: var(--gh-text); }
.lm-summary .ok { color: #22c55e; }
.lm-summary .bad { color: #f56c6c; }
.lm-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.lm-dot.up { background: #22c55e; box-shadow: 0 0 0 2px rgba(34,197,94,.18); }
.lm-dot.down { background: #f56c6c; box-shadow: 0 0 0 2px rgba(245,108,108,.18); }
.lm-up-txt { color: #22c55e; font-size: 13px; }
.lm-down-txt { color: #f56c6c; font-size: 13px; }
.lm-proxy { color: #e6a23c; }
.lm-cert { font-size: 12px; }
.cert-ok { color: #22c55e; }
.cert-warn { color: #e6a23c; }
.cert-danger { color: #f56c6c; font-weight: 500; }
.lm-lat { font-size: 11px; margin-top: 2px; max-width: 130px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.lm-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; margin-bottom: 18px; }
.lm-title { margin: 0 0 6px; font-size: 18px; }
.lm-hint { margin: 0; font-size: 12px; color: var(--gh-text-dim); }
.lm-name { font-weight: 700; }
.lm-url { color: var(--gh-primary); text-decoration: none; font-size: 12px; word-break: break-all; }
.lm-url:hover { text-decoration: underline; }
.lm-desc { font-size: 12px; color: var(--gh-text-dim); }
.lm-empty { margin-top: 16px; text-align: center; padding: 28px; border: 1px dashed var(--gh-border); border-radius: 12px; color: var(--gh-text-dim); font-size: 13px; }
</style>
