import { useEffect, useRef, useState } from 'react'
import { request } from './api'
import { editConfig, saveConfig, validateConfig } from './config'
import { useAction, useResource } from './hooks'
import type { Config } from './types'
async function loadConfig(): Promise<Config> {
  const config = await request<Config>('/config')
  if (!config?.ai || (config.ai.profiles != null && !Array.isArray(config.ai.profiles))) throw new Error('/config · 配置格式错误：需要包含 ai 分区及 profiles 方案列表')
  return { ...config, ai: { ...config.ai, profiles: config.ai.profiles || [] } }
}
export function useConfig(enabled = true) {
  const remote = useResource(loadConfig, [], enabled)
  const [draft, setDraft] = useState<Config>()
  const [saved, setSaved] = useState<Config>()
  const dirty = !!draft && JSON.stringify(draft) !== JSON.stringify(saved)
  const dirtyRef = useRef(dirty); dirtyRef.current = dirty
  const action = useAction()
  useEffect(() => {
    if (!remote.data || dirtyRef.current) return
    const clean = editConfig(remote.data); setDraft(clean); setSaved(clean)
  }, [remote.data])
  const save = async () => {
    const result = await action.run(async () => {
      if (!draft) throw new Error('配置尚未加载')
      const error = validateConfig(draft)
      if (error) throw new Error(error)
      await request('/config', saveConfig(draft))
      return loadConfig()
    }, '配置已保存。')
    if (result.ok) { const clean = editConfig(result.data); setDraft(clean); setSaved(clean) }
  }
  return { draft, dirty, saved, setDraft, save, discard: () => setDraft(saved), loading: remote.loading, error: remote.error, saving: action.busy, refresh: remote.refresh }
}
