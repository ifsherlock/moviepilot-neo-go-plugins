import type { Job } from './types'
export function jobState(job: Job) {
  const status = job.result?.challenge_id ? job.result.status : undefined
  if (status === 'ready') return 'queued'
  if (status === 'resuming') return 'running'
  return status || job.state
}
export function isWaitingVerification(job: Job) { return jobState(job) === 'waiting_verification' }
