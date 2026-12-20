import { ApiError, listOf, request } from './api'
import { isWaitingVerification } from './jobState'
import type { Job, OnlineChallengeResult } from './types'

export const challengePath = (id: string) => '/online/challenges/' + encodeURIComponent(id)

// Queue attempts keep their original waiting snapshot; the challenge owns the live outcome.
export async function loadOnlineJobs(): Promise<Job[]> {
  const jobs = listOf(await request<Job[]>('/jobs'))
  return Promise.all(jobs.map(async job => {
    const id = job.result?.challenge_id
    if (!id || !isWaitingVerification(job)) return job
    try {
      const view = await request<OnlineChallengeResult>(challengePath(id))
      return { ...job, error: view.challenge.error || job.error, result: { ...job.result, ...view } }
    } catch (error) {
      if (!(error instanceof ApiError) || ![404, 410].includes(error.status)) throw error
      return { ...job, error: '验证已失效，请重新下载。', result: { ...job.result, status: 'expired' } }
    }
  }))
}
