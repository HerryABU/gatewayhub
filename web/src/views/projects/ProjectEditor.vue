<template>
  <div class="pe-root">
    <!-- 前置：代理模式选择（分区固定时以只读徽章呈现） -->
    <template v-if="!fixedMode">
      <div class="pe-mode-title">{{ t('projects.chooseMode') }}</div>
      <div class="pe-modes">
      <div class="pe-mode" :class="{ active: form.mode === 'path' }" @click="form.mode = 'path'">
        <div class="pe-mode-head">
          <span class="pe-mode-ico">📁</span>
          <b>{{ t('projects.modePath') }}</b>
          <el-tag size="small" type="primary">GatewayHub 特色</el-tag>
        </div>
        <div class="pe-mode-desc">对外 /转发名/... → 后端；自动响应改写、Cookie 隔离、第三方 SDK 适配与自动探测，后端零改配置。</div>
      </div>
      <div class="pe-mode" :class="{ active: form.mode === 'classic' }" @click="form.mode = 'classic'">
        <div class="pe-mode-head">
          <span class="pe-mode-ico">🌐</span>
          <b>{{ t('projects.modeClassic') }}</b>
          <el-tag size="small" type="success">Nginx / Caddy / Traefik</el-tag>
        </div>
        <div class="pe-mode-desc">按域名 + 路径转发；支持多节点负载均衡、健康检查、限流、认证与 TLS，兼容传统网关语义。</div>
      </div>
      </div>
    </template>
    <div v-else class="pe-fixed-mode">
      <el-tag size="small" :type="fixedMode === 'path' ? 'primary' : 'success'">
        {{ fixedMode === 'path' ? t('projects.aggregationTitle') : t('projects.proxyTitle') }}
      </el-tag>
      <span>{{ fixedMode === 'path' ? t('projects.pathFixedHint') : t('projects.classicFixedHint') }}</span>
    </div>

    <el-tabs v-model="tab" class="pe-tabs">
      <!-- 基础 -->
      <el-tab-pane :label="t('projects.base')" name="base">
        <el-form :model="form" label-width="110px" size="small">
          <el-form-item label="项目名称" required>
            <el-input v-model="form.name" placeholder="如：订单服务 / blog.example.com" />
          </el-form-item>
          <el-form-item label="备注">
            <el-input v-model="form.description" placeholder="可选，仅管理台展示" />
          </el-form-item>
          <el-form-item label="启用">
            <el-switch v-model="form.enabled" />
          </el-form-item>

          <template v-if="form.mode === 'path'">
            <el-divider content-position="left">路径式入口</el-divider>
            <el-form-item label="转发名" required>
              <el-input v-model="form.prefix" placeholder="如 demo，访问 /demo/...">
                <template #prepend>/</template>
                <template #append>/...</template>
              </el-input>
            </el-form-item>
            <el-form-item label="目标路径">
              <el-input v-model="form.options.backend_path" placeholder="可选，如 /api/v1（拼在后端地址后）" />
            </el-form-item>
          </template>

          <template v-else>
            <el-divider content-position="left">经典入口</el-divider>
            <el-form-item label="绑定域名">
              <el-select v-model="form.domains" multiple filterable allow-create default-first-option
                placeholder="留空=任意域名，回车可输入新域名" style="width:100%" />
            </el-form-item>
            <el-form-item label="监听端口">
              <el-input v-model="form.listen" placeholder="如 :80 / :443 / :8080（留空自动）" />
            </el-form-item>
            <el-form-item label="匹配类型">
              <el-select v-model="form.match_type" style="width:100%">
                <el-option v-for="o in MATCH_OPTIONS" :key="o.value" :value="o.value" :label="o.label" />
              </el-select>
            </el-form-item>
            <el-form-item label="匹配路径">
              <el-input v-model="form.path_pattern" placeholder="/ 或 /api" />
            </el-form-item>
          </template>
        </el-form>
      </el-tab-pane>

      <!-- 后端与负载 -->
      <el-tab-pane :label="t('projects.backendTab')" name="backend">
        <div class="pe-subtitle">后端节点</div>
        <div v-for="(b, i) in form.backends" :key="i" class="pe-backend-row">
          <el-input v-model="b.url" placeholder="http://127.0.0.1:8080" style="flex:1" />
          <el-input-number v-model="b.weight" :min="1" :max="100" size="small" controls-position="right" style="width:90px" />
          <el-checkbox v-model="b.backup" title="备用节点">备</el-checkbox>
          <el-button size="small" type="danger" plain :disabled="form.backends.length <= 1" @click="form.backends.splice(i, 1)">删</el-button>
        </div>
        <el-button size="small" plain @click="form.backends.push({ url: '', weight: 1, backup: false })">+ 添加后端</el-button>

        <el-divider content-position="left">负载均衡与健康检查</el-divider>
        <el-form :model="form" label-width="110px" size="small">
          <el-form-item label="负载策略">
            <el-select v-model="form.strategy" style="width:100%">
              <el-option v-for="o in STRATEGY_OPTIONS" :key="o.value" :value="o.value" :label="o.label" />
            </el-select>
            <div class="pe-hint" v-if="form.mode === 'path'">路径式默认使用第一个后端；多节点负载请用经典模式</div>
          </el-form-item>
          <el-form-item label="健康检查路径">
            <el-input v-model="form.options.health_check_path" placeholder="如 /health，留空关闭主动探测" />
          </el-form-item>
          <el-form-item label="超时(秒)">
            <el-input-number v-model="form.options.timeout" :min="1" :max="600" size="small" />
          </el-form-item>
          <el-form-item label="后端自签证书">
            <el-switch v-model="form.options.tls_skip_verify" />
          </el-form-item>
          <el-form-item label="WebSocket">
            <el-switch v-model="form.options.websocket" />
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- TLS -->
      <el-tab-pane :label="t('projects.tlsTab')" name="tls">
        <el-form :model="form" label-width="110px" size="small">
          <el-form-item label="启用 HTTPS">
            <el-switch v-model="form.tls.enabled" />
          </el-form-item>
          <el-form-item label="证书文件">
            <el-input v-model="form.tls.cert_file" placeholder="/etc/ssl/site.crt" />
          </el-form-item>
          <el-form-item label="私钥文件">
            <el-input v-model="form.tls.key_file" placeholder="/etc/ssl/site.key" />
          </el-form-item>
          <el-form-item label="自动证书标记">
            <el-switch v-model="form.tls.auto" />
            <div class="pe-hint">离线单文件模式不会私自申请 ACME 证书；请填 cert/key 或由前置代理终止 TLS</div>
          </el-form-item>
          <el-form-item label="强制 HTTPS">
            <el-switch v-model="form.options.force_https" />
            <div class="pe-hint">导出 nginx/Caddy/Traefik 配置时生效</div>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 高级 -->
      <el-tab-pane :label="t('projects.advanced')" name="advanced">
        <el-form :model="form" label-width="110px" size="small">
          <el-divider content-position="left">路径改写与压缩</el-divider>
          <el-form-item label="剥离前缀">
            <el-input v-model="form.options.strip_prefix" placeholder="如 /api（经典模式）" />
          </el-form-item>
          <el-form-item label="追加前缀">
            <el-input v-model="form.options.add_prefix" placeholder="如 /v2" />
          </el-form-item>
          <el-form-item label="响应压缩">
            <el-switch v-model="form.options.gzip" />
          </el-form-item>

          <el-divider content-position="left">安全防护</el-divider>
          <el-form-item label="限流速率">
            <el-input v-model="form.options.rate_limit" placeholder="如 10r/s（留空不限流）" />
          </el-form-item>
          <el-form-item label="限流突发">
            <el-input-number v-model="form.options.rate_burst" :min="1" :max="1000" size="small" />
          </el-form-item>
          <el-form-item label="基础认证">
            <el-input v-model="form.options.basic_auth_users" type="textarea" :rows="3"
              placeholder="每行一个 user:password，支持 bcrypt / {SHA} 哈希" />
          </el-form-item>
          <el-form-item label="IP 白名单">
            <el-input v-model="form.options.ip_allow" placeholder="逗号分隔 CIDR，如 10.0.0.0/8" />
          </el-form-item>
          <el-form-item label="IP 黑名单">
            <el-input v-model="form.options.ip_deny" placeholder="逗号分隔 CIDR" />
          </el-form-item>

          <el-divider content-position="left">头改写</el-divider>
          <el-form-item label="请求头">
            <el-input :model-value="headersToText(form.options.request_headers)"
              @update:model-value="v => form.options.request_headers = textToHeaders(v)"
              type="textarea" :rows="3" placeholder="每行 Key=Value，如 X-Real-IP=$remote_addr" />
          </el-form-item>
          <el-form-item label="响应头">
            <el-input :model-value="headersToText(form.options.response_headers)"
              @update:model-value="v => form.options.response_headers = textToHeaders(v)"
              type="textarea" :rows="3" placeholder="每行 Key=Value，如 X-Frame-Options=SAMEORIGIN" />
          </el-form-item>

          <template v-if="form.mode === 'path'">
            <el-divider content-position="left">路径式专属</el-divider>
            <el-form-item label="自动探测">
              <el-switch v-model="form.options.auto_config" />
              <div class="pe-hint">自动填充 Cookie 帽子、WAF 头、SDK 适配等（手动值优先）</div>
            </el-form-item>
            <el-form-item label="完全透传">
              <el-switch v-model="form.options.passthrough" />
            </el-form-item>
            <el-form-item label="Cookie 帽">
              <el-input v-model="form.options.cookie_hat" placeholder="留空由自动探测填充" />
            </el-form-item>
          </template>
        </el-form>
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MODE_LABELS, STRATEGY_OPTIONS, MATCH_OPTIONS, headersToText, textToHeaders } from './utils'

const { t } = useI18n()
const props = defineProps({
  modelValue: { type: Object, required: true },
  fixedMode: { type: String, default: '' }
})
const emit = defineEmits(['update:modelValue'])
const tab = ref('base')
const form = ref(props.modelValue)
if (props.fixedMode) form.value.mode = props.fixedMode

watch(() => props.modelValue, v => { form.value = v }, { deep: false })
watch(form, v => emit('update:modelValue', v), { deep: true })
</script>

<style scoped>
.pe-mode-title { font-size: 13px; font-weight: 600; margin-bottom: 8px; }
.pe-modes { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-bottom: 14px; }
.pe-mode { border: 2px solid var(--gh-border); border-radius: 10px; padding: 12px; cursor: pointer; background: var(--gh-panel); transition: all .2s; }
.pe-mode:hover { border-color: rgba(var(--gh-primary-rgb), .4); }
.pe-mode.active { border-color: var(--gh-primary); box-shadow: 0 0 0 3px rgba(var(--gh-primary-rgb), .12); }
.pe-mode-head { display: flex; align-items: center; gap: 8px; font-size: 14px; }
.pe-mode-ico { font-size: 18px; }
.pe-mode-desc { font-size: 12px; color: var(--gh-text-dim); margin-top: 8px; line-height: 1.5; }
.pe-subtitle { font-size: 13px; font-weight: 600; margin-bottom: 8px; }
.pe-fixed-mode { display: flex; align-items: center; gap: 10px; margin-bottom: 12px; font-size: 12px; color: var(--gh-text-dim); }
.pe-backend-row { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
.pe-hint { font-size: 11px; color: var(--gh-text-dim); line-height: 1.5; margin-top: 4px; }
@media (max-width: 760px) { .pe-modes { grid-template-columns: 1fr; } }
</style>
