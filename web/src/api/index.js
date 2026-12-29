import axios from 'axios'
import { clearAuth } from '../store'
import { joinBase } from '../base'

// baseURL 使用动态部署根：无前缀部署为 /api，子路径 /{name}/ 部署为 /{name}/api
const api = axios.create({ baseURL: joinBase('api'), timeout: 15000 })

api.interceptors.request.use((config) => {
  const token = localStorage.getItem('gw_token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  return config
})

api.interceptors.response.use(
  (res) => res.data,
  (err) => {
    if (err.response && err.response.status === 401) {
      clearAuth()
      if (window.location.pathname !== joinBase('')) window.location.assign(joinBase(''))
    }
    return Promise.reject(err)
  }
)

export default {
  // 认证
  login: (data) => api.post('/auth/login', data),
  refresh: () => api.post('/auth/refresh'),
  changePassword: (data) => api.put('/auth/password', data),
  // 建站向导
  setupStatus: () => api.get('/setup/status'),
  setupConfigure: (data) => api.post('/setup/configure', data),
  // 站点设置
  getSettings: () => api.get('/settings'),
  updateSettings: (data) => api.put('/settings', data),
  // 友情链接：纯跳转，不经反向代理；列表公开，增删改需管理员
  listFriendLinks: () => api.get('/friend-links'),
  createFriendLink: (data) => api.post('/friend-links', data),
  updateFriendLink: (id, data) => api.put(`/friend-links/${encodeURIComponent(id)}`, data),
  deleteFriendLink: (id) => api.delete(`/friend-links/${encodeURIComponent(id)}`),
  checkFriendLinks: () => api.get('/friend-links/check', { timeout: 60000 }),
  // 网站公告板（Markdown）：列表公开（管理员可见草稿），增删改需管理员
  listAnnouncements: () => api.get('/announcements'),
  getAnnouncement: (id) => api.get(`/announcements/${id}`),
  createAnnouncement: (data) => api.post('/announcements', data),
  updateAnnouncement: (id, data) => api.put(`/announcements/${id}`, data),
  patchAnnouncement: (id, data) => api.patch(`/announcements/${id}`, data),
  deleteAnnouncement: (id) => api.delete(`/announcements/${id}`),
  // 路由
  listRoutes: () => api.get('/routes'),
  createRoute: (data) => api.post('/routes', data),
  updateRoute: (prefix, data) => api.put(`/routes/${prefix}`, data),
  deleteRoute: (prefix) => api.delete(`/routes/${prefix}`),
  updateRouteStatus: (prefix, status) => api.patch(`/routes/${prefix}/status`, { status }),
  // 统计
  overview: () => api.get('/stats/overview'),
  routesStats: (days = 7) => api.get('/stats/routes', { params: { days } }),
  trend: (prefix, days = 7) => api.get('/stats/trend', { params: { prefix, days } }),
  cleanup: (retainDays) => api.post('/stats/cleanup', { retain_days: retainDays }),
  // 地理
  geo: (days = 7) => api.get('/stats/geo', { params: { days } }),
  // 访问日志：客户端指纹 / 威胁判定 / 流量 / 泄露处置
  listLogs: (params) => api.get('/logs', { params }),
  logFacets: () => api.get('/logs/facets'),
  logSummary: () => api.get('/logs/summary'),
  // 合规
  compliance: () => api.get('/compliance'),
  // 健康检查
  healthStatus: () => api.get('/health'),
  healthCheckNow: () => api.post('/health/check'),
  // 安全防护
  listIPRules: () => api.get('/security/ips'),
  createIPRule: (data) => api.post('/security/ips', data),
  deleteIPRule: (id) => api.delete(`/security/ips/${id}`),
  listAPIRules: () => api.get('/security/apis'),
  createAPIRule: (data) => api.post('/security/apis', data),
  deleteAPIRule: (id) => api.delete(`/security/apis/${id}`),
  // 数据库迁移
  migrateInfo: () => api.get('/migrate/info'),
  migrateTest: (data) => api.post('/migrate/test', data),
  migrateRun: (data) => api.post('/migrate/run', data),
  // 数据库备份
  backupCreate: () => api.post('/backup'),
  backupList: () => api.get('/backup/list'),
  backupDelete: (id) => api.delete(`/backup/${id}`),
  // 路径隔离网关
  isolationServices: () => api.get('/isolation/services'),
  probeIsolationMode: (target, service) => api.post('/isolation/probe', { target, service }),
  isolationMetrics: () => api.get('/isolation/metrics'),
  isolationAudit: (limit = 50) => api.get('/isolation/audit', { params: { limit } }),
  setIsolationMode: (name, mode) => api.patch(`/isolation/services/${encodeURIComponent(name)}/mode`, { mode }),
  isolationReload: () => api.post('/isolation/reload'),
  // 宝塔式傻瓜项目配置（路径式 / 经典反向代理）
  getPorts: () => api.get('/projects/ports'),
  savePorts: (data) => api.put('/projects/ports', data),
  listProjects: () => api.get('/projects'),
  getProject: (id) => api.get(`/projects/${id}`),
  saveProject: (data) => data.id ? api.put(`/projects/${data.id}`, data) : api.post('/projects', data),
  deleteProject: (id) => api.delete(`/projects/${id}`),
  setProjectStatus: (id, enabled) => api.patch(`/projects/${id}/status`, { enabled }),
  reloadProjects: () => api.post('/projects/reload'),
  // 统一网关引擎（Nginx / Caddy / Traefik 语法兼容）
  unifiedStatus: () => api.get('/unified/status'),
  unifiedProfile: () => api.get('/unified/profile'),
  unifiedParse: (data) => api.post('/unified/parse', data, { timeout: 60000 }),
  unifiedApply: (data) => api.post('/unified/apply', data, { timeout: 60000 }),
  unifiedDeactivate: () => api.post('/unified/deactivate'),
  unifiedList: () => api.get('/unified/list'),
  unifiedActivate: (id) => api.post(`/unified/activate/${id}`),
  unifiedExport: (format = 'nginx', id = '') => api.get('/unified/export', { params: { format, id } }),
  // GitHub Release 自动更新
  updaterStatus: () => api.get('/updater/status'),
  updaterCheck: () => api.post('/updater/check', {}, { timeout: 60000 }),
  updaterInstall: (data = {}) => api.post('/updater/install', data, { timeout: 600000 }),
  updaterRestart: () => api.post('/updater/restart'),
  updaterRollback: () => api.post('/updater/rollback')
}
