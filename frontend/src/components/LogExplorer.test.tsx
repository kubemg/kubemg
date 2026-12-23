/**
 * @vitest-environment jsdom
 */
import { act, cleanup, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import type { Cluster } from '../api/types'
import { LogExplorer } from './LogExplorer'

const page = vi.hoisted(() => ({ range: '7d', answers: {} as Record<string, (text: string) => void> }))
vi.mock('../state/timerange-context', () => ({ useTimeRange: () => ({ range: page.range, setRange: () => {} }) }))
vi.mock('../lib/useSource', () => ({ useSource: () => 'on' }))
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()),
  queryLogs: (_id: number, { range }: { range: string }) =>
    new Promise((resolve) => {
      page.answers[range] = (message) =>
        resolve({ result: { entries: [{ time: '2026-01-01T00:00:00Z', message, namespace: 'shop', pod: 'web', container: 'app' }] } })
    }),
}))
Element.prototype.scrollTo = () => {}
afterEach(cleanup)

it('shows the search for the window that is selected, not the one that answered last', async () => {
  const view = () => <LogExplorer cluster={{ id: 1, name: 'edge' } as Cluster} />
  const { container, rerender } = render(view())
  await act(async () => {})
  page.range = '1h'
  rerender(view())
  await act(async () => {})
  await act(async () => page.answers['1h']('from the last hour'))
  await act(async () => page.answers['7d']('from the last week'))
  expect(container.textContent).toContain('from the last hour')
  expect(container.textContent).not.toContain('from the last week')
})
