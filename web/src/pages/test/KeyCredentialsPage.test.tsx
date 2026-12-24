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
  vi.setSystemTime(new Date('2026-05-12T09:00:00Z'))
  const requests: string[] = []
  const detailPath = '/api/v1/key-credentials/7'
  vi.stubGlobal('fetch', async (input: string, init: RequestInit) => {
    requests.push(`${init.method ?? 'GET'} ${input}`)
    if (input.startsWith(`${detailPath}/models?`)) {
      const range = new URL(input, location.href).searchParams.get('range')
      const summary = { request_count: 5, input_tokens: 15, output_tokens: 5, reasoning_tokens: 0, cache_read_tokens: 0,
        cache_creation_tokens: 0, total_tokens: 20, cost_usd: 1.2, unavailable_cost_count: 0, cost_available: true }
      return Response.json({ range, models: [{ model: 'gpt-demo', ...summary }], summary })
    }
    if (input === `${detailPath}/quota-history`) {
      return Response.json({ provider: 'codex', windows: [], selected_window: null, cycles: [] })
    }
    if (input.startsWith(`${detailPath}/errors?`)) {
      const more = !input.includes('cursor=next')
      return Response.json({
        events: [{ id: more ? '2' : '1', status_code: 429, model: 'gpt-demo', body_summary: more ? 'First error' : 'Earlier error',
          timestamp: '2026-05-12T09:00:00Z', code: 'rate_limit', model_retry_after: '2026-05-12T09:05:00Z' }],
        has_more: more, next_cursor: more ? 'next' : undefined,
      })
    }
    return Response.json({
      timezone: 'Asia/Shanghai', page: 1, page_size: 10, total_count: 1, total_pages: 1,
      type_counts: [{ type: 'codex', count: 1 }],
      identities: [{
        type: 'codex', id: '7', disabled: requests.length === 1,
        cooldown_until: requests.length === 1 ? undefined : '2026-05-12T09:02:00Z',
        cooldowns: requests.length === 1 ? [] : [
          { scope: 'credential', reason: 'credential_quota', retry_at: '2026-05-12T09:02:00Z' },
          { scope: 'model', model_key: 'gpt-demo', reason: 'quota', retry_at: '2026-05-12T09:01:45Z' },
        ],
        name: 'account@example.com', alias: 'Team A', displayName: 'Team A', file_name: 'account.json',
        priority: 3, active_until: '2027-01-02T08:00:00Z',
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
    expect(host.textContent).not.toContain('Global statistics')
    expect(host.textContent).not.toContain('codex #7')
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
      expect(row.querySelector('[data-credential-cooldown]')?.textContent).toContain('Cooling down 00:01:00')
      expect(row.textContent).toContain('Credential quota exhausted')
      expect(row.querySelector('[data-model-cooldowns]')?.textContent).toContain('1 model cooling down')
      expect(row.querySelector('[data-credential-status-toggle]')).toBeNull()
      expect(row.querySelector('button[aria-busy]')).toBeNull()
      expect(row.querySelector('[data-credential-detail-trigger]')?.textContent).toContain('Team A')
      expect(row.textContent).toContain('P3')
      expect(row.querySelector('[aria-label*="Expires at: 2027-01-02 08:00:00 UTC"]')).not.toBeNull()
      expect(row.querySelector('button[aria-haspopup="dialog"]:not([data-model-cooldowns])')).toBeNull()
    }
    await act(async () => host.querySelector<HTMLButtonElement>('[data-credential-detail-trigger]')!.click())
    const drawer = document.querySelector('[role="dialog"]')!
    expect(drawer.querySelector('[data-credential-cooldown]')?.getAttribute('aria-label')).toContain('2026-05-12 09:02:00 UTC')
    await act(async () => drawer.querySelector<HTMLButtonElement>('[data-model-cooldowns]')!.click())
    const details = document.querySelectorAll('[role="dialog"]')[1]
    expect(details.textContent).toContain('gpt-demo')
    expect(details.textContent).toContain('Quota limit')
    expect(details.textContent).toContain('00:00:45')
    await act(async () => details.querySelector<HTMLButtonElement>('button[aria-label="Close"]')!.click())
    await act(async () => vi.advanceTimersByTimeAsync(400))
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1)
    expect(drawer.textContent).toContain('account@example.com')
    expect(drawer.textContent).toContain('account.json')
    expect(drawer.textContent).toContain('Expires at: 2027-01-02 08:00:00 UTC')
    expect(drawer.textContent).toContain('Cumulative statistics')
    expect(drawer.textContent).not.toContain('Reset statistics')
    expect(drawer.querySelector('[data-quota-key]')).not.toBeNull()
    expect(drawer.querySelector('[data-credential-model-usage]')?.textContent).toContain('gpt-demo')
    expect(requests.at(-1)).toBe(`GET ${detailPath}/models?range=today`)
    await act(async () => drawer.querySelector<HTMLButtonElement>('[data-model-range="30d"]')!.click())
    expect(requests.at(-1)).toBe(`GET ${detailPath}/models?range=30d`)
    await act(async () => vi.advanceTimersByTimeAsync(59600))
    expect(document.querySelector('[data-credential-cooldown]')).toBeNull()
    expect(document.querySelector('[data-model-cooldowns]')).toBeNull()
    expect(requests.filter(request => request.startsWith('GET /api/v1/key-credentials?'))).toHaveLength(3)
    const tab = (name: string) => drawer.querySelector<HTMLButtonElement>(`[data-credential-detail-tab="${name}"]`)
    expect(tab('requests')).toBeNull()
    await act(async () => tab('quota-history')!.click())
    expect(requests.at(-1)).toBe(`GET ${detailPath}/quota-history`)
    expect(drawer.querySelector('[data-codex-quota-cycles]')).not.toBeNull()
    await act(async () => tab('errors')!.click())
    expect(drawer.textContent).toContain('First error')
    expect(drawer.textContent).toContain('Earlier error')
    expect(drawer.textContent).toContain('2026/05/12 09:05:00')
    expect(requests.at(-1)).toBe(`GET ${detailPath}/errors?page_size=50&cursor=next`)
    expect(requests.every(request => request.startsWith('GET /api/v1/key-credentials'))).toBe(true)
  } finally {
    await act(async () => root.unmount())
    host.remove()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  }
})
