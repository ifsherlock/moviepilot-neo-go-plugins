import { resolveMediaImageUrl } from '@/lib/mediaImage'

export function posterUrl(raw?: string): string | undefined {
  const mapped = resolveMediaImageUrl(raw, 'w185')
  if (!mapped) return undefined
  // 沙箱使用页面地址定位宿主，不依赖 opaque origin 或主站存储。
  if (mapped.startsWith('https://image.tmdb.org/') || mapped.startsWith('http://image.tmdb.org/')) {
    return new URL('/api/v1/system/cache/image?' + new URLSearchParams({ url: mapped }), window.location.href).href
  }
  return mapped.startsWith('/api/') ? new URL(mapped, window.location.href).href : mapped
}
