<template>
  <div class="pb-root">
    <div class="pb-card">
      <div class="pb-ico">🧩</div>
      <div class="pb-body">
        <div class="pb-title">{{ t('projects.aggregationPort') }}</div>
        <div class="pb-port">:{{ ports.aggregation_port || 8088 }}</div>
        <div class="pb-desc">{{ t('projects.aggregationDesc') }}</div>
      </div>
    </div>

    <div class="pb-card accent">
      <div class="pb-ico">🌐</div>
      <div class="pb-body">
        <div class="pb-title">{{ t('projects.proxyPort') }}</div>
        <div class="pb-port">:{{ ports.proxy_port || '-' }}</div>
        <div class="pb-desc">{{ t('projects.proxyDesc') }}</div>
      </div>
    </div>

    <el-button size="small" plain @click="openEdit" class="pb-btn">⚙️ {{ t('projects.portSettings') }}</el-button>

    <el-dialog v-model="show" :title="t('projects.portSettings')" width="420px">
      <el-form :model="form" label-width="150px" size="small">
        <el-form-item :label="t('projects.aggregationPort')">
          <el-input-number v-model="form.aggregation_port" :min="1" :max="65535" />
        </el-form-item>
        <el-form-item :label="t('projects.proxyPort')">
          <el-input-number v-model="form.proxy_port" :min="0" :max="65535" />
          <div class="pb-hint">0 = 关闭反向代理监听</div>
        </el-form-item>
      </el-form>
      <div class="pb-hint">{{ t('projects.portRestart') }}</div>
      <template #footer>
        <el-button size="small" @click="show = false">{{ t('common.cancel') }}</el-button>
        <el-button size="small" type="primary" :loading="saving" @click="save">{{ t('common.save') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import api from '../../api'

const { t } = useI18n()
const ports = ref({ aggregation_port: 8088, proxy_port: 9080, tls_port: 0 })
const form = ref({ aggregation_port: 8088, proxy_port: 9080 })
const show = ref(false)
const saving = ref(false)

async function load() {
  try {
    const res = await api.getPorts()
    if (res.code === 0) ports.value = res.data || ports.value
  } catch (e) {}
}

function openEdit() {
  form.value = { aggregation_port: ports.value.aggregation_port, proxy_port: ports.value.proxy_port }
  show.value = true
}

async function save() {
  saving.value = true
  try {
    const res = await api.savePorts(form.value)
    if (res.code !== 0) return ElMessage.error(res.message || t('common.failed'))
    ElMessage.success(t('common.success') + '，' + t('projects.portRestart'))
    show.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.response?.data?.message || t('common.failed'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.pb-root { display: flex; gap: 12px; align-items: stretch; flex-wrap: wrap; }
.pb-card { flex: 1; min-width: 220px; display: flex; gap: 12px; align-items: center;
  border: 1px solid var(--gh-border); border-radius: 10px; padding: 12px 14px; background: var(--gh-panel); }
.pb-card.accent { border-color: rgba(var(--gh-primary-rgb), .35); background: linear-gradient(120deg, rgba(var(--gh-primary-rgb), .08), var(--gh-panel)); }
.pb-ico { font-size: 26px; }
.pb-title { font-size: 12px; color: var(--gh-text-dim); }
.pb-port { font-size: 22px; font-weight: 700; color: var(--gh-primary); font-family: Consolas, monospace; }
.pb-desc { font-size: 11px; color: var(--gh-text-dim); margin-top: 2px; }
.pb-btn { align-self: center; }
.pb-hint { font-size: 11px; color: var(--gh-text-dim); margin-top: 6px; }
</style>
