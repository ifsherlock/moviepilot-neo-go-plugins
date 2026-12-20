import { useCallback, useEffect, useRef, useState } from 'react'
import { errorText } from './api'
import { notify, shortMessage, type MessageLevel } from './messages'
export function useResource<T>(load: () => Promise<T>, dependencies: unknown[] = [], enabled = true) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(enabled)
  const loader = useRef(load); loader.current = load
  const sequence = useRef(0)
  const refresh = useCallback(async () => {
    const id = ++sequence.current
    setLoading(true); setError('')
    try { const value = await loader.current(); if (id === sequence.current) setData(value) }
    catch (err) { if (id === sequence.current) setError(errorText(err)) }
    finally { if (id === sequence.current) setLoading(false) }
  }, [])
  useEffect(() => {
    setData(undefined)
    if (enabled) void refresh()
    return () => { sequence.current++ }
    // 资源身份决定重新加载，loader 通过 ref 取得最新函数。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...dependencies, enabled, refresh])
  return { data, error, loading, refresh }
}
export function useAction() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const lock = useRef(false)
  const run = async <T,>(action: () => Promise<T>, message: string, level: MessageLevel = 'success'): Promise<{ ok: true; data: T } | { ok: false }> => {
    if (lock.current) return { ok: false }
    lock.current = true; setBusy(true); setError('')
    try { const data = await action(); if (message) void notify(level, message); return { ok: true, data } }
    catch (err) { const message = shortMessage(err); setError(message); void notify('error', message); return { ok: false } }
    finally { lock.current = false; setBusy(false) }
  }
  return { busy, error, run }
}
