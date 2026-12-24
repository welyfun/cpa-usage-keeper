import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { InlineNotice } from '@/components/ui/InlineNotice'
import { CredentialsSection } from '@/components/usage/credentials/CredentialsSection'
import { CredentialProviderFilterBar } from '@/components/usage/credentials/CredentialProviderFilterBar'
import { CredentialDetailDrawer } from '@/components/usage/credentials/CredentialDetailDrawer'
import { credentialProviderFilterTypes, type CredentialProviderFilterKey } from '@/components/usage/credentials/credentialProviderFilters'
import type { CredentialListContentMode, CredentialViewMode } from '@/components/usage/credentials/credentialListPreferences'
import { buildCredentialRows, CREDENTIALS_PAGE_SIZE } from '@/components/usage/credentials/credentialViewModels'
import { QUOTA_CACHE_REFRESH_INTERVAL_MS } from '@/components/usage/credentials/useQuotaCache'
import { KeyViewerShell, type KeyViewerPageProps } from '@/features/key-viewer/KeyViewerShell'
import { ApiError, fetchKeyCredentials, isCostsBusy, type UsageIdentityPageSort } from '@/lib/api'
import type { KeyCredential, KeyCredentialsResponse, UsageIdentity, UsageQuotaCheckResponse } from '@/lib/types'

// 共享展示组件使用本地 ID 匹配额度，不向浏览器提供管理接口使用的 auth_index。
function viewerRows(items: KeyCredential[]) {
  const quotas = new Map<string, UsageQuotaCheckResponse>()
  const identities = items.map((item): UsageIdentity => {
    quotas.set(item.id, { id: item.id, quota: item.quota ?? [], refreshed_at: item.quota_refreshed_at })
    return {
      ...item, ...item.period_stats, identity: item.id, priority: item.priority ?? 0,
      auth_type: 1, auth_type_name: 'Credential', provider: item.type, prefix: '', is_deleted: false,
      output_tokens: 0, reasoning_tokens: 0, last_aggregated_usage_event_id: '', created_at: '', updated_at: '',
    }
  })
  return buildCredentialRows(identities, quotas)
}

export function KeyCredentialsPage(props: KeyViewerPageProps) {
  const { t } = useTranslation()
  const { onAuthRequired } = props
  const [provider, setProvider] = useState<CredentialProviderFilterKey>('all')
  const [activeOnly, setActiveOnly] = useState(false)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(CREDENTIALS_PAGE_SIZE)
  const [sort, setSort] = useState<UsageIdentityPageSort>('total_requests')
  const [viewMode, setViewMode] = useState<CredentialViewMode>('cards')
  const [contentMode, setContentMode] = useState<CredentialListContentMode>('quota')
  const [selectedId, setSelectedId] = useState<string>()
  const query = useMemo(() => ({
    types: credentialProviderFilterTypes('credentials', provider), activeOnly, sort, page, pageSize,
  }), [provider, activeOnly, sort, page, pageSize])
  const [result, setResult] = useState<{ query: typeof query; data: KeyCredentialsResponse }>()
  // 筛选和翻页后不沿用上一页的账号或统计，轮询同一页时保留可见内容。
  const data = result?.query === query ? result.data : undefined
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const pending = useRef<AbortController | null>(null)

  const load = useCallback(async (background = false) => {
    if (background && pending.current) return
    pending.current?.abort()
    const controller = new AbortController()
    pending.current = controller
    if (!background) setLoading(true)
    try {
      const response = await fetchKeyCredentials(query, controller.signal)
      if (controller.signal.aborted) return
      if (query.page > Math.max(1, response.total_pages)) {
        setPage(Math.max(1, response.total_pages))
        return
      }
      setResult({ query, data: response })
      setError('')
      setSelectedId(id => response.identities.some(item => item.id === id) ? id : undefined)
    } catch (err) {
      if (controller.signal.aborted) return
      if (err instanceof ApiError && err.status === 401) {
        onAuthRequired?.()
        return
      }
      setError(isCostsBusy(err) ? 'key_analysis.costs_busy' : 'usage_stats.credentials_viewer_error')
    } finally {
      if (!controller.signal.aborted) {
        pending.current = null
        setLoading(false)
      }
    }
  }, [query, onAuthRequired])

  useEffect(() => {
    void load()
    const timer = window.setInterval(() => void load(true), QUOTA_CACHE_REFRESH_INTERVAL_MS)
    return () => {
      window.clearInterval(timer)
      pending.current?.abort()
    }
  }, [load])

  const rows = useMemo(() => viewerRows(data?.identities ?? []), [data])
  const selected = rows.find(row => row.identity.id === selectedId)
  return (
    <KeyViewerShell {...props} activePage="credentials" onRefresh={() => void load()} refreshing={loading}>
      {error && <InlineNotice variant="danger" role="alert">{t(error)}</InlineNotice>}
      <CredentialProviderFilterBar scope="credentials" typeCounts={result?.data.type_counts ?? []} value={provider}
        onChange={value => { setProvider(value); setPage(1) }} />
      <CredentialsSection readOnly
        rows={rows} timeZone={data?.timezone} loading={loading}
        total={data?.total_count ?? 0} totalPages={data?.total_pages ?? 0}
        page={page} onPageChange={setPage} pageSize={pageSize} onPageSizeChange={size => { setPageSize(size); setPage(1) }}
        sort={sort} onSortChange={value => { setSort(value); setPage(1) }}
        activeOnly={activeOnly} onActiveOnlyChange={value => { setActiveOnly(value); setPage(1) }}
        viewMode={viewMode} onViewModeChange={setViewMode}
        listContentMode={contentMode} onListContentModeChange={setContentMode}
        onOpenDetails={row => setSelectedId(row.identity.id)}
      />
      <CredentialDetailDrawer keyViewer open={!!selected}
        selection={selected ? { kind: 'credential', row: selected } : null}
        timeZone={data?.timezone} onAuthRequired={onAuthRequired} onClose={() => setSelectedId(undefined)} />
    </KeyViewerShell>
  )
}
