import { request } from './api'
import type { Media } from './types'
export type CatalogType = 'all' | 'movie' | 'tv'
export interface CatalogItem {
  id: string
  title: string
  year: string
  media_type: string
  poster?: string
  target_count: number
  season_count: number
  subtitle_count?: number
}
export interface CatalogStatus { state: string; refreshing: boolean; media_count: number; target_count: number; indexed_at?: string; error?: string }
export interface CatalogPage { refreshing: boolean; error?: string; indexed_at?: string; items: CatalogItem[]; total: number; page: number; page_size: number; has_more: boolean }
export interface CatalogTarget extends Media { size?: number; name?: string; subtitle_count?: number }
export interface CatalogDetail { media: CatalogItem; seasons: number[]; targets: CatalogTarget[] }
export interface CatalogQuery { query: string; type: CatalogType; page: number; page_size: number }
export class CatalogIndexError extends Error { readonly name = 'CatalogIndexError' }
export async function loadCatalog(query: CatalogQuery): Promise<CatalogPage> {
  const page = await request<CatalogPage>('/catalog?' + new URLSearchParams({ ...query, page: String(query.page), page_size: String(query.page_size) }))
  if (!page || !Array.isArray(page.items) || typeof page.total !== 'number' || typeof page.has_more !== 'boolean' || typeof page.refreshing !== 'boolean') throw new Error('/catalog 返回格式错误：需要 items、total、page、page_size、has_more、refreshing')
  if (page.error) throw new CatalogIndexError('/catalog · ' + page.error)
  return page
}
export async function loadTargets(item: CatalogItem): Promise<CatalogDetail> {
  const detail = await request<CatalogDetail>('/catalog/targets?' + new URLSearchParams({ id: item.id }))
  if (!detail?.media || !Array.isArray(detail.targets) || !Array.isArray(detail.seasons)) throw new Error('/catalog/targets 返回格式错误：需要 media、seasons、targets')
  return detail
}
export const catalogTypeName = (type: string) => type === 'tv' ? '剧集' : type === 'movie' ? '电影' : '视频'
