import { QueryClient, useQuery } from '@tanstack/react-query'
import { errorText } from './api'
import { CatalogIndexError, loadCatalog, loadTargets, type CatalogItem, type CatalogQuery } from './catalog'

const CATALOG_KEY = ['subtitle-catalog'] as const
// 与 Neo 的查询时效一致。实例只活在当前 iframe，不持久化账户或媒体数据。
export const catalogQueryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: query => query.state.status === 'error' ? 0 : 15_000,
      gcTime: 5 * 60_000,
      retry: false,
      refetchOnWindowFocus: false,
    },
  },
})

export function useCatalog(query: CatalogQuery, enabled = true) {
  const result = useQuery({
    queryKey: [...CATALOG_KEY, 'list', query],
    queryFn: () => loadCatalog(query),
    enabled,
  }, catalogQueryClient)
  return { data: result.data, loading: result.isFetching, error: result.error ? errorText(result.error) : '', indexFailed: result.error instanceof CatalogIndexError, refresh: result.refetch }
}

export function useCatalogTargets(item?: CatalogItem) {
  const result = useQuery({
    queryKey: [...CATALOG_KEY, 'detail', item?.id],
    queryFn: () => loadTargets(item!),
    enabled: !!item,
  }, catalogQueryClient)
  return { data: result.data, loading: result.isFetching, error: result.error ? errorText(result.error) : '', refresh: result.refetch }
}

export const invalidateCatalog = () => catalogQueryClient.invalidateQueries({ queryKey: CATALOG_KEY })
