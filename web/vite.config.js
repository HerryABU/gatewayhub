import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  // base 用相对路径 './'：构建产物内所有资源引用（js/css/img/动态 chunk）均为相对路径，
  // 配合前端运行时基于 import.meta.url 推导部署根，可部署在任意子路径 /{name}/ 下
  // （自建反向代理 /{name}/ → 网关，前缀由反代决定，严禁硬编码）。
  base: './',
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://localhost:8088',
        changeOrigin: true
      }
    }
  },
  build: {
    outDir: 'dist',
    // 必须清空：dist 被 Go embed 整目录打包，旧 hash 的 js/css 不清会跟着进 exe，
    // 体积虚胖（实测 60MB→4.3MB）且泄漏历史版本产物。留 false 曾累积 26 个旧文件。
    emptyOutDir: true,
    // 显式关闭 source map：发布产物不应带 .map，否则源码可被还原。
    // 虽然 vite 默认就是 false，但写死避免依赖默认值被上游改动。
    sourcemap: false,
    chunkSizeWarningLimit: 2000
  }
})
