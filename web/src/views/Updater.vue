<template>
  <div class="upd-root">
    <div class="upd-hero">
      <div>
        <div class="upd-title">{{ t('updater.title') }}</div>
        <div class="upd-sub">{{ t('updater.sub') }}</div>
      </div>
      <el-tag :type="status.update_available ? 'warning' : 'success'" effect="dark">
        {{ status.update_available ? t('updater.available') : t('updater.latest') }}
      </el-tag>
    </div>

    <div class="upd-cards">
      <div class="upd-card">
        <div class="upd-card-label">{{ t('updater.current') }}</div>
        <div class="upd-card-val">{{ status.current_version || '-' }}</div>
      </div>
      <div class="upd-card">
        <div class="upd-card-label">{{ t('updater.latestVer') }}</div>
        <div class="upd-card-val">{{ status.latest_version || '-' }}</div>
      </div>
      <div class="upd-card">
        <div class="upd-card-label">{{ t('updater.asset') }}</div>
        <div class="upd-card-val small">{{ status.asset_name || '-' }}</div>
      </div>
      <div class="upd-card">
        <div class="upd-card-label">{{ t('updater.checked') }}</div>
        <div class="upd-card-val small">{{ status.checked_at || '-' }}</div>
      </div>
    </div>

    <div class="upd-bar">
      <el-button type="primary" :loading="checking" @click="check">{{ t('updater.check') }}</el-button>
      <el-button type="success" :disabled="!status.update_available" :loading="installing" @click="install">
        {{ t('updater.install') }}
      </el-button>
      <el-button :disabled="!status.restart_pending" @click="restart">{{ t('updater.restart') }}</el-button>
      <el-button type="warning" plain @click="rollback">{{ t('updater.rollback') }}</el-button>
    </div>

    <el-alert v-if="status.last_error" type="error" :closable="false" show-icon :title="status.last_error" class="upd-alert" />
    <el-alert v-if="status.restart_pending" type="success" :closable="false" show-icon
      :title="t('updater.restartHint')" class="upd-alert" />
    <el-alert v-if="status.dev_binary" type="info" :closable="false" show-icon
      :title="t('updater.devHint')" class="upd-alert" />

    <div class="upd-section">{{ t('updater.notes') }}</div>
    <pre class="upd-notes">{{ status.release_notes || t('updater.noNotes') }}</pre>
    <div v-if="status.release_url" class="upd-link">
      Release: <a :href="status.release_url" target="_blank" rel="noopener">{{ status.release_url }}</a>
    </div>

    <div class="upd-section">{{ t('updater.cliHint') }}</div>
    <pre class="upd-cli">gatewayhub update check
gatewayhub update install -restart
gatewayhub update status
gatewayhub update rollback</pre>
    <div class="upd-tip">{{ t('updater.autoConfig') }}</div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const { t } = useI18n()
const status = ref({})
const checking = ref(false)
const installing = ref(false)

async function loadStatus() {
  try {
    const res = await api.updaterStatus()
    if (res.code === 0) status.value = res.data || {}
  } catch (e) {}
}

async function check() {
  checking.value = true
  try {
    const res = await api.updaterCheck()
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    status.value = res.data || {}
    ElMessage.success(status.value.update_available ? t('updater.available') : t('updater.latest'))
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    checking.value = false
  }
}

async function install() {
  await ElMessageBox.confirm(t('updater.installConfirm'), t('common.warning'), { type: 'warning' })
  installing.value = true
  try {
    const res = await api.updaterInstall()
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    status.value = res.data?.status || status.value
    ElMessage.success(res.data?.message || t('common.success'))
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    installing.value = false
  }
}

async function restart() {
  await ElMessageBox.confirm(t('updater.restartConfirm'), t('common.warning'), { type: 'warning' })
  try {
    const res = await api.updaterRestart()
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
  } catch (e) {
    // 重启导致连接中断属预期
  }
}

async function rollback() {
  await ElMessageBox.confirm(t('updater.rollbackConfirm'), t('common.warning'), { type: 'warning' })
  try {
    const res = await api.updaterRollback()
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success(t('common.success'))
    await loadStatus()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  }
}

onMounted(loadStatus)
</script>

<style scoped>
.upd-root { display: flex; flex-direction: column; gap: 14px; }
.upd-hero { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.upd-title { font-size: 17px; font-weight: 700; color: var(--gh-primary); }
.upd-sub { font-size: 12px; color: var(--gh-text-dim); margin-top: 4px; }
.upd-cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; }
.upd-card { border: 1px solid var(--gh-border); border-radius: 10px; padding: 14px; background: var(--gh-panel); }
.upd-card-label { font-size: 12px; color: var(--gh-text-dim); }
.upd-card-val { font-size: 22px; font-weight: 700; margin-top: 6px; word-break: break-all; }
.upd-card-val.small { font-size: 13px; }
.upd-bar { display: flex; gap: 10px; flex-wrap: wrap; }
.upd-alert { margin-top: 2px; }
.upd-section { font-size: 14px; font-weight: 600; margin-top: 6px; }
.upd-notes, .upd-cli { background: var(--gh-panel); border: 1px solid var(--gh-border); border-radius: 8px;
  padding: 12px; font-family: Consolas, 'Courier New', monospace; font-size: 12px; line-height: 1.6;
  white-space: pre-wrap; word-break: break-all; margin: 0; max-height: 260px; overflow: auto; }
.upd-link { font-size: 12px; color: var(--gh-text-dim); }
.upd-link a { color: var(--gh-primary); }
.upd-tip { font-size: 12px; color: var(--gh-text-dim); }
</style>
