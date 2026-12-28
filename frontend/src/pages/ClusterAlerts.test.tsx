/**
 * @vitest-environment jsdom
 */
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { Link, MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, expect, it, vi } from 'vitest'

import { ConfirmProvider } from '../state/ConfirmProvider'
import { ResultProvider } from '../state/ResultProvider'
import { ClusterAlerts } from './ClusterAlerts'

const alarm = {
  namespace: 'shop', name: 'kubemg-web', kind: 'deployments', target: 'web', condition: 'down', condition_label: 'Unavailable',
  for: '5m', severity: 'warning', expr: '', created_at: '2026-01-01T00:00:00Z',
}
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()),
  fetchObservability: async () => ({ sources: [{ kind: 'alerts', enabled: true }] }),
  fetchFiringAlerts: async () => ({ alerts: [] }),
  fetchSilences: async () => [],
  fetchAlarms: async (id: number) => ({ available: true, items: id === 1 ? [alarm] : [] }),
  fetchAlarmCatalogue: async () => ({
    conditions: { deployments: [{ key: 'down', label: 'Unavailable', description: '', default_for: '5m', default_severity: 'warning' }] },
    durations: ['5m'],
  }),
}))
vi.mock('../components/AppShell', () => ({ AppShell: ({ children }: { children: ReactNode }) => <div>{children}</div> }))
vi.mock('../state/auth-context', () => ({ useAuth: () => ({ user: { id: 1, role: 'admin' } }) }))
vi.mock('../state/clusters-context', () => ({
  useClusters: () => ({
    loading: false,
    clusters: [1, 2].map((id) => ({ id, name: `c${id}`, connection_mode: 'agent', agent_attached: true, namespaces: [] })),
  }),
}))

afterEach(cleanup)
const settle = () => act(async () => void (await new Promise((resolve) => setTimeout(resolve, 20))))

// Alarms are named after what they watch, so staging and prod share names, and
// a save sent to the wrong one overwrites its alarm.
it('closes an alarm being edited when the cluster changes', async () => {
  render(
    <MemoryRouter initialEntries={['/clusters/1/alerts']}>
      <ConfirmProvider>
        <ResultProvider>
          <Link to="/clusters/2/alerts">next cluster</Link>
          <Routes>
            <Route path="/clusters/:id/alerts" element={<ClusterAlerts />} />
          </Routes>
        </ResultProvider>
      </ConfirmProvider>
    </MemoryRouter>,
  )
  await settle()
  fireEvent.click(screen.getByRole('button', { name: 'Change alarm' }))
  await settle()
  expect(screen.getByText('Save alarm')).toBeTruthy()
  fireEvent.click(screen.getByText('next cluster'))
  await settle()
  expect(screen.queryByText('Save alarm')).toBeNull()
})
