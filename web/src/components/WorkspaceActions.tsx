import { FolderOpen, History, Settings2 } from 'lucide-react'
import { Button } from '../ui'
interface Props {
  running?: number
  onBrowse: () => void
  onJobs: () => void
  onSettings: () => void
}
export function WorkspaceActions({ running = 0, onBrowse, onJobs, onSettings }: Props) {
  return <>
    <Button variant="ghost" size="icon" aria-label="高级目录浏览" title="高级目录浏览" onClick={onBrowse}><FolderOpen size={16} aria-hidden /></Button>
    <Button variant="ghost" size="icon" className="queue-action" aria-label="队列与历史" title={running ? '队列与历史 · ' + running + ' 个任务运行中' : '队列与历史'} onClick={onJobs}><History size={16} aria-hidden />{running > 0 && <span className="queue-running" aria-hidden />}</Button>
    <Button variant="ghost" size="icon" aria-label="插件设置" title="插件设置" onClick={onSettings}><Settings2 size={16} aria-hidden /></Button>
  </>
}
