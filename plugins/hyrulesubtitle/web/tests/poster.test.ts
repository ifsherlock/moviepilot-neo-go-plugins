import { describe, expect, it } from 'vitest'
import { posterUrl } from '../src/poster'

describe('宿主封面缓存', () => {
  it('官方短时签名封面直接使用宿主代理，不再包装图片缓存', () => {
    const raw = '/api/v1/plugin/artwork?token=signed-fixture'
    expect(posterUrl(raw)).toBe(new URL(raw, window.location.href).href)
  })
  it.each(['/cover.jpg', 'https://image.tmdb.org/t/p/w500/cover.jpg', 'http://image.tmdb.org/t/p/original/cover.jpg'])( 'TMDB 图片使用公开宿主缓存：%s', raw => {
    const url = new URL(posterUrl(raw)!)
    expect(url.origin).toBe(new URL(window.location.href).origin)
    expect(url.pathname).toBe('/api/v1/system/cache/image')
    expect(url.searchParams.get('url')).toBe(raw.startsWith('/') ? 'https://image.tmdb.org/t/p/w185/cover.jpg' : raw)
    expect([...url.searchParams.keys()]).toEqual(['url'])
  })
  it('沿用官方豆瓣映射并转换为宿主绝对地址', () => {
    const raw = 'https://img.doubanio.com/view/photo/a.jpg'
    const url = new URL(posterUrl(raw)!)
    expect(url.origin).toBe(new URL(window.location.href).origin)
    expect(url.pathname).toBe('/api/v1/system/img/0')
    expect(url.searchParams.get('imgurl')).toBe(raw)
  })
  it('站内图片使用宿主地址，其他来源不生成第二套代理', () => {
    expect(posterUrl('/api/v1/system/img/0?imgurl=a')).toBe(new URL('/api/v1/system/img/0?imgurl=a', window.location.href).href)
    expect(posterUrl('https://example.invalid/cover.jpg')).toBe('https://example.invalid/cover.jpg')
    expect(posterUrl('https://image.tmdb.org.example.invalid/a.jpg')).toBe('https://image.tmdb.org.example.invalid/a.jpg')
    expect(posterUrl(' ')).toBeUndefined()
  })
})
