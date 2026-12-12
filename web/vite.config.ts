import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const rootEnv = loadEnv(mode, '..', '')
  const env = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process?.env || {}
  const port = env.SERVER_PORT || env.PORT || rootEnv.SERVER_PORT || rootEnv.PORT || '9091'
  const apiTarget = env.VITE_API_TARGET || rootEnv.VITE_API_TARGET || `http://localhost:${port}`
  const rawDevPort = Number(env.VITE_DEV_PORT || rootEnv.VITE_DEV_PORT || 5173)

  return {
    plugins: [react()],
    server: {
      port: Number.isFinite(rawDevPort) && rawDevPort > 0 ? rawDevPort : 5173,
      proxy: {
        '/api': apiTarget,
        '/v1': apiTarget,
        '/healthz': apiTarget,
      },
    },
  }
})
