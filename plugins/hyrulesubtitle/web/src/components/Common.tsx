import { useId, type ReactNode } from 'react'
import { AlertTriangle } from 'lucide-react'
import { Button, EmptyState, Label } from '../ui'
import { messageDetails, shortMessage } from '../messages'
export function Field({ label, children, hint }: { label: string; children: (id: string) => ReactNode; hint?: string }) {
  const id = useId()
  return <div className="field"><Label htmlFor={id}>{label}</Label>{children(id)}{hint && <p className="muted">{hint}</p>}</div>
}
export function LoadError({ error, retry }: { error: string; retry: () => void }) {
  if (!error) return null
  return <div role="alert" className="load-error stack compact">
    <EmptyState icon={<AlertTriangle size={20} />} title="暂时无法加载" description={shortMessage(error)} action={<Button size="sm" variant="secondary" onClick={retry}>重试</Button>} />
    <details className="muted"><summary>查看详情</summary><p className="break details-content">{messageDetails(error)}</p></details>
  </div>
}
export function formatTime(value?: string | number) {
  if (!value) return '—'
  const date = new Date(typeof value === 'number' && value < 1e12 ? value * 1000 : value)
  return Number.isNaN(date.valueOf()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}
export function formatBytes(value?: number) {
  if (value == null) return '—'
  if (value < 1024) return value + ' B'
  const units = ['KB', 'MB', 'GB', 'TB']; let size = value / 1024; let unit = 0
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++ }
  return size.toFixed(1) + ' ' + units[unit]
}
