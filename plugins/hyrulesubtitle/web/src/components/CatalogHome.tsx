import { useEffect, useState, type ReactNode } from 'react'
import { Captions, Film } from 'lucide-react'
import { Badge, Button, EmptyState, Skeleton, Surface } from '../ui'
import { catalogTypeName, type CatalogItem, type CatalogPage, type CatalogQuery } from '../catalog'
import { posterUrl } from '../poster'
import { LoadError } from './Common'
import { CatalogToolbar } from './CatalogToolbar'
interface Props {
  page?: CatalogPage
  query: CatalogQuery
  loading: boolean
  refreshing: boolean
  error: string
  onSearch: (query: CatalogQuery) => void
  onRefresh: () => void
  onRetry: () => void
  onOpen: (item: CatalogItem) => void
  actions?: ReactNode
}
function Poster({ item }: { item: CatalogItem }) {
  const [failed, setFailed] = useState(false)
  const src = posterUrl(item.poster)
  useEffect(() => { setFailed(false) }, [item.poster])
  return <span className="catalog-poster">{src && !failed ? <img src={src} alt="" loading="lazy" decoding="async" referrerPolicy="no-referrer" onError={() => setFailed(true)} /> : <Film size={24} aria-hidden />}</span>
}
export function CatalogHome({ page, query, loading, refreshing, error, onSearch, onRefresh, onRetry, onOpen, actions }: Props) {
  const indexing = !!page?.refreshing
  const loadError = error || page?.error || ''
  return <section className="catalog-home" aria-label="媒体资源列表">
    <CatalogToolbar query={query} loading={loading} refreshing={refreshing || indexing} onSearch={onSearch} onRefresh={onRefresh} actions={actions} />
    <div className="catalog-viewport" role="region" aria-label="媒体资源结果" tabIndex={0}>
      <LoadError error={loadError} retry={onRetry} />
      {loading && !page ? <div className="stack" aria-label="正在读取媒体资源">{[0, 1, 2].map(index => <Skeleton key={index} className="catalog-skeleton" />)}</div> : page?.items.length ? <>
        <div className="catalog-list">{page.items.map(item => <Surface key={item.id} padding="none" className="catalog-resource">
          <Button variant="ghost" className={'catalog-card' + ((item.subtitle_count ?? 0) > 0 ? ' has-subtitles' : '')} onClick={() => onOpen(item)} aria-label={'打开资源 ' + item.title} title={item.title}>
            <Poster item={item} />
            {(item.subtitle_count ?? 0) > 0 && <span className="catalog-subtitle-corner" role="img" title={'已有 ' + item.subtitle_count + ' 份字幕'} aria-label={'已有 ' + item.subtitle_count + ' 份字幕'}><Captions size={18} aria-hidden /></span>}
            <span className="catalog-copy">
              <span className="catalog-meta"><Badge>{catalogTypeName(item.media_type)}</Badge>{item.year && <span className="muted tabular-nums">{item.year}</span>}</span>
              <strong>{item.title}</strong>
              <span className="catalog-facts muted tabular-nums">{item.target_count} 个媒体文件{item.season_count > 0 ? ' · ' + item.season_count + ' 季' : ''}</span>
            </span>
          </Button>
        </Surface>)}</div>
        <div className="row spread wrap"><span className="muted tabular-nums">共 {page.total} 个资源 · 第 {page.page} 页</span><div className="row"><Button variant="secondary" size="sm" disabled={loading || page.page <= 1} onClick={() => onSearch({ ...query, page: page.page - 1 })}>上一页</Button><Button variant="secondary" size="sm" disabled={loading || !page.has_more} onClick={() => onSearch({ ...query, page: page.page + 1 })}>下一页</Button></div></div>
      </> : !loadError && !indexing && <EmptyState title="暂无媒体资源" description="没有找到已整理的资源，可调整关键词、类型或刷新媒体库清单。" />}
    </div>
  </section>
}
