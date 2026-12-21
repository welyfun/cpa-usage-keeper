// @vitest-environment happy-dom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { expect, it, vi } from 'vitest'
import i18n from '@/i18n'
import { KeyCredentialsPage } from '../KeyCredentialsPage'

globalThis.IS_REACT_ACT_ENVIRONMENT = true

it('shows global credentials, polls only the viewer endpoint and keeps both views and details read-only', async () => {
  await i18n.changeLanguage('en')
  vi.useFakeTimers()
  const requests: string[] = []
  vi.stubGlobal('fetch', async (input: string, init: RequestInit) => {
    requests.push(`${init.method ?? 'GET'} ${input}`)
    return Response.json({
      timezone: 'Asia/Shanghai', page: 1, page_size: 10, total_count: 1, total_pages: 1,
      type_counts: [{ type: 'codex', count: 1 }],
      identities: [{
        type: 'codex', id: '7', disabled: true,
        period_stats: { total_requests: 100, success_count: 95, failure_count: 5, total_tokens: 400, input_tokens: 250, cache_read_tokens: 50 },
        quota: [{ key: 'five_hour', label: '5h', usedPercent: requests.length === 1 ? 25 : 30, resetAt: '2026-05-12T10:00:00Z' }],
        quota_refreshed_at: '2026-05-12T09:00:00Z',
      }],
    })
  })
  const host = document.createElement('div')
  document.body.append(host)
  const root = createRoot(host)
  try {
    await act(async () => root.render(<KeyCredentialsPage onNavigate={() => {}} />))
    expect(host.querySelector('[href="/key-credentials"]')).not.toBeNull()
    expect(host.textContent).toContain('Global statistics')
    expect(host.textContent).toContain('codex #7')
    expect(host.textContent).toContain('Disabled')
    expect(host.textContent).toContain('95.00%')
    expect(host.textContent).toContain('Quota updated')
    expect(requests).toHaveLength(1)
    expect(requests[0]).toContain('active_only=false')
    const quota = () => host.querySelector('[data-quota-key="five_hour"]')?.textContent
    expect(quota()).toContain('75%')
    await act(async () => vi.advanceTimersByTimeAsync(60000))
    expect(quota()).toContain('70%')
    expect(requests).toHaveLength(2)
    for (const selector of ['[data-credential-card]', '[data-credential-list-row]']) {
      if (selector.includes('list')) await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="List view"]')!.click())
      const row = host.querySelector(selector)!
      expect(row.querySelector('[data-credential-status-toggle]')).toBeNull()
      expect(row.querySelector('button[aria-busy]')).toBeNull()
      expect(row.querySelector('[data-credential-detail-trigger]')).not.toBeNull()
    }
    await act(async () => host.querySelector<HTMLButtonElement>('[data-credential-detail-trigger]')!.click())
    const drawer = document.querySelector('[role="dialog"]')!
    expect(drawer.textContent).toContain('Cumulative statistics')
    expect(drawer.querySelector('[data-quota-key]')).not.toBeNull()
    expect(drawer.querySelector('[role="tablist"]')).toBeNull()
    await act(async () => vi.advanceTimersByTimeAsync(60000))
    expect(requests).toHaveLength(3)
    expect(requests.every(request => request.startsWith('GET /api/v1/key-credentials?'))).toBe(true)
  } finally {
    await act(async () => root.unmount())
    host.remove()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  }
})
