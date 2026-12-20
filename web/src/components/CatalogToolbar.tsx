import { useEffect, useRef, useState, type ReactNode } from 'react'
import { RefreshCw } from 'lucide-react'
import { Button, SearchInput, Select, Surface } from '../ui'
import type { CatalogQuery } from '../catalog'
interface Props {
  query: CatalogQuery
  loading: boolean
  refreshing: boolean
  onSearch: (query: CatalogQuery) => void
  onRefresh: () => void
  actions?: ReactNode
}
export function CatalogToolbar({ query, loading, refreshing, onSearch, onRefresh, actions }: Props) {
  const [keyword, setKeyword] = useState(query.query)
  const [type, setType] = useState(query.type)
  const search = useRef<HTMLInputElement>(null)
  const refreshLabel = refreshing ? '正在更新媒体库清单' : '刷新媒体库清单'
  useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if (search.current?.closest('[hidden]') || document.querySelector('[role="dialog"], [role="alertdialog"]')) return
      if (event.key !== '/' || (event.target instanceof HTMLElement && event.target.closest('input,textarea,[contenteditable=true]'))) return
      event.preventDefault(); search.current?.focus()
    }
    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [])
  return <Surface padding="sm" className="catalog-toolbar" role="search" aria-label="媒体搜索与操作">
    <form className="catalog-search" onSubmit={event => { event.preventDefault(); onSearch({ ...query, query: keyword.trim(), type, page: 1 }) }}>
      <SearchInput ref={search} className="catalog-keyword" size="sm" aria-label="片名、剧名或文件关键词" title="搜索片名、剧名或文件关键词（/）" value={keyword} onValueChange={setKeyword} placeholder="搜索片名、剧名或文件关键词" />
      <Select className="catalog-type" size="sm" aria-label="类型" value={type} onValueChange={value => setType(value as CatalogQuery['type'])} options={[{ value: 'all', label: '全部类型' }, { value: 'movie', label: '电影' }, { value: 'tv', label: '剧集' }]} />
      <Button type="submit" size="sm" variant="primary" title="搜索媒体" loading={loading} disabled={loading}>搜索</Button>
      <Button size="icon" variant="ghost" aria-label={refreshLabel} title={refreshLabel} aria-busy={refreshing} disabled={loading || refreshing} loading={refreshing} onClick={onRefresh}><RefreshCw size={16} aria-hidden /></Button>
      {actions && <div className="row catalog-actions">{actions}</div>}
    </form>
    {refreshing && <span role="status" className="sr-only">{refreshLabel}，完成后自动显示资源。</span>}
  </Surface>
}
