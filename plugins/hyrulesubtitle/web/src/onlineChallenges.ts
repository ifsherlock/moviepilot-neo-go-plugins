import { ApiError, listOf, request } from './api'
import { isWaitingVerification } from './jobState'
import type { Job, OnlineChallengeResult } from './types'

export const challengePath = (id: string) => '/online/challenges/' + encodeURIComponent(id)

export async function startSubHDVerification(renew = false) {
  const view = await request<Partial<OnlineChallengeResult>>(renew ? '/online/subhd/renew' : '/online/subhd/verify', {})
  if (view?.status === 'verified') return { status: 'verified', expiresAt: view.grant_expires_at } as const
  if (view?.status === 'waiting_verification' && view.challenge_id && view.challenge?.id === view.challenge_id &&
    view.challenge.kind === 'wechat' && /^[0-9]{6}$/.test(view.challenge.code || '') && !view.job_id) {
    return { status: 'waiting_verification', id: view.challenge_id } as const
  }
  throw new Error(view?.challenge?.error || 'SubHD 未返回有效的公众号验证状态，请重试。')
}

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
