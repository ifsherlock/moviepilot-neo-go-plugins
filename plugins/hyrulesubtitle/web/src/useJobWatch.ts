import { useEffect, useState } from 'react'
import { listOf, request } from './api'
import { isWaitingVerification, jobState } from './jobState'
import { loadOnlineJobs } from './onlineChallenges'
import { useResource } from './hooks'
import { notify, shortMessage } from './messages'
import { TERMINAL, type Job, type OnlineChallengeResult } from './types'
type Source = 'local' | 'ai'
interface Pending { id: string; source: Source; requestId?: string; deferred?: string }
export function useJobWatch(onFinished: () => void) {
  const [pending, setPending] = useState<Pending[]>([])
  const [verificationJob, openVerification] = useState<Job>()
  const identity = pending.map(item => item.source + ':' + item.id).join(',')
  const resource = useResource(async () => {
    const local = await loadOnlineJobs()
    const ai = pending.some(item => item.source === 'ai') ? listOf(await request<Job[]>('/ai/jobs')) : []
    return { local, ai }
  }, [identity], pending.length > 0)
  const verificationId = verificationJob?.result?.challenge_id
  const closeVerification = () => {
    openVerification(undefined)
    setPending(previous => previous.map(item => item.source === 'local' && item.id === verificationJob?.id
      ? { ...item, deferred: verificationId } : item))
  }
  useEffect(() => {
    if (!resource.data || !pending.length) return
    const { local, ai } = resource.data
    // 查询期间状态会短暂变为 resuming，保持已打开的弹窗和倒计时。
    if (!verificationJob) {
      const waiting = local.find(job => job.kind === 'online' && isWaitingVerification(job) && job.result?.challenge_id &&
        pending.some(item => item.source === 'local' && item.id === job.id && item.deferred !== job.result?.challenge_id))
      if (waiting) openVerification(waiting)
    } else {
      const current = local.find(job => job.result?.challenge_id === verificationId)
      if (current?.result?.continuation_job_id || current?.result?.status === 'cancelled') openVerification(undefined)
    }
    const done: { item: Pending; job: Job }[] = []
    const continued = new Map<string, string>()
    for (const item of pending) {
      let job = (item.source === 'local' ? local : ai).find(job => job.id === item.id)
      if (item.source === 'ai' && job?.state === 'completed') {
        // 识别完成后还需等海拉鲁回写完成，不能把 AI 完成当作已写入。
        job = local.find(job => job.kind === 'ai_completed' && ['ai:' + item.requestId + ':success', 'ai:' + item.requestId + ':failure'].includes(job.key || ''))
      }
      if (item.source === 'local' && job?.result?.continuation_job_id && job.result.continuation_job_id !== item.id) {
        continued.set(item.id, job.result.continuation_job_id)
        continue
      }
      if (job && TERMINAL.has(jobState(job))) done.push({ item, job })
    }
    if (continued.size) setPending(previous => previous.map(item => item.source === 'local' && continued.has(item.id) ? { ...item, id: continued.get(item.id)! } : item).filter((item, index, all) => all.findIndex(other => other.source === item.source && other.id === item.id) === index))
    if (!done.length) return
    setPending(previous => previous.filter(item => !done.some(value => value.item.id === item.id && value.item.source === item.source)))
    const errors = done.filter(item => ['failed', 'expired'].includes(jobState(item.job))).map(item => shortMessage(item.job.error || '字幕处理失败'))
    if (errors.length) void notify('error', errors.join('；'))
    if (done.some(item => jobState(item.job) === 'completed')) {
      void notify('success', '字幕任务已完成。')
    } else if (!errors.length) void notify('info', '任务已取消。')
    onFinished()
  }, [resource.data, pending, onFinished, verificationJob, verificationId])
  useEffect(() => {
    if (!pending.length || resource.error) return
    const timer = window.setInterval(() => { if (!document.hidden) void resource.refresh() }, 4000)
    return () => window.clearInterval(timer)
  }, [pending.length, resource.error, resource.refresh])
  const add = (id: string, source: Source, requestId?: string) => {
    setPending(previous => previous.some(item => item.id === id && item.source === source) ? previous : [...previous, { id, source, requestId }])
  }
  const verification = (view: OnlineChallengeResult) => {
    const id = view.continuation_job_id
    if (id) setPending(previous => [...previous.filter(item => item.source !== 'local' || ![view.job_id, id].includes(item.id)), { id, source: 'local' }])
    else if (TERMINAL.has(view.status)) setPending(previous => previous.filter(item => item.source !== 'local' || item.id !== view.job_id))
  }
  return { add, verification, verificationId, openVerification, closeVerification, count: pending.length, error: resource.error, refresh: resource.refresh }
}
