/**
 * @vitest-environment jsdom
 */
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import type { Cluster } from '../api/types'
import { invalidateQueries } from '../lib/query'
import { ConfirmProvider } from '../state/ConfirmProvider'
import { ResultProvider } from '../state/ResultProvider'
import { Explore } from './Explore'

const shown = vi.hoisted(() => ({ clusters: [] as Cluster[], fetchNamespaces: vi.fn(), auth: { user: { id: 1, role: 'admin' } } }))
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()),
  fetchNamespaces: shown.fetchNamespaces,
  fetchPods: async () => ['prod', 'staging'].map((namespace) => ({
    name: 'postgres-0', namespace, phase: 'Running', ready: 1, total: 1, restarts: 0,
    created_at: '2026-01-01T00:00:00Z', containers: [], ephemeral_containers: [],
  })),
  fetchPodListMetrics: async () => ({ available: false, reason: 'none', pods: [] }),
  fetchVulnFindings: () => Promise.reject(new Error('off')),
}))
vi.mock('../components/AppShell', () => ({
  AppShell: ({ children, scope }: { children: ReactNode; scope?: ReactNode }) => <div>{scope}{children}</div>,
}))
vi.mock('../components/NamespaceSignals', () => ({ NamespaceSignals: () => null }))
vi.mock('../state/auth-context', () => ({ useAuth: () => shown.auth }))
vi.mock('../state/clusters-context', () => ({ useClusters: () => ({ clusters: shown.clusters, loading: false }) }))
vi.mock('../state/timerange-context', () => ({ useTimeRange: () => ({ range: '1h' }) }))
vi.mock('../state/inventory-context', () => {
  const inventory = { discovered: [], categories: [], ready: true, refresh() {} }
  return { useInventory: () => inventory }
})
vi.mock('../components/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: ({ target }: { target: { namespace?: string; pod?: { namespace: string } } }) => (
    <p>opened {target.namespace} with the pod of {target.pod?.namespace}</p>
  ),
}))

const cluster = (over: Partial<Cluster> = {}) =>
  ({ id: 1, name: 'edge', connection_mode: 'agent', agent_attached: true, namespaces: [], k8s_role: 'view', status: 'healthy', ...over }) as Cluster
const page = () => (
  <BrowserRouter>
    <ConfirmProvider>
      <ResultProvider>
        <Routes>
          <Route path="/clusters/:id/*" element={<Explore />} />
        </Routes>
      </ResultProvider>
    </ConfirmProvider>
  </BrowserRouter>
)
const settle = () => act(async () => void (await new Promise((resolve) => setTimeout(resolve, 20))))

beforeEach(() => {
  invalidateQueries()
  localStorage.clear()
  shown.clusters = [cluster()]
  shown.fetchNamespaces.mockReset()
  shown.fetchNamespaces.mockResolvedValue({ scoped: false, namespaces: [{ name: 'prod' }, { name: 'staging' }] })
})
afterEach(cleanup)

it('opens the pod of the row whose menu was used', async () => {
  window.history.replaceState(null, '', '/clusters/1/pods?ns=*')
  render(page())
  await settle()
  fireEvent.click(screen.getAllByRole('button', { name: 'Actions for postgres-0' })[1])
  fireEvent.click(await screen.findByText('View details'))
  await settle()
  expect(document.body.textContent).toContain('opened staging with the pod of staging')
})
