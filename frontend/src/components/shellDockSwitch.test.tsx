/**
 * @vitest-environment jsdom
 */
import { act, cleanup, render, screen } from '@testing-library/react'
import { useEffect } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { ShellDockContext } from '../state/shell-dock-context'
import { ShellDock } from './ShellDock'

const late = vi.hoisted(() => ({ answers: {} as Record<number, () => void> }))
const running = (url: string) => ({
  enabled: true, available: true, recorded: true, idle_timeout_seconds: 900, max_lifetime_seconds: 3600,
  kubectl_url: url, status: { exists: true, ready: true, phase: 'Running' },
})
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()),
  startShell: async (id: number) => running(`cluster-${id}`),
  fetchShell: (id: number) =>
    new Promise((resolve) => {
      late.answers[id] = () => resolve(running(`cluster-${id}`))
    }),
}))
// A closing socket reports its end after the terminal is gone.
vi.mock('./ShellTerminal', () => ({
  ShellTerminal: ({ clusterId, onEnded }: { clusterId: number; onEnded: () => void }) => {
    // eslint-disable-next-line react-hooks/exhaustive-deps
    useEffect(() => () => onEnded(), [clusterId])
    return <p>terminal on {clusterId}</p>
  },
}))
afterEach(cleanup)

it('ignores the cluster it was moved away from', async () => {
  const dock = (clusterId: number) => (
    <ShellDockContext.Provider
      value={{ open: true, clusterId, clusterName: `c${clusterId}`, expanded: false, openOn() {}, toggle() {}, close() {}, setExpanded() {} }}
    >
      <ShellDock />
    </ShellDockContext.Provider>
  )
  const view = render(dock(1))
  await screen.findByText('terminal on 1')
  view.rerender(dock(2))
  await screen.findByText('terminal on 2')
  await act(async () => late.answers[1]())
  expect(document.body.textContent).toContain('cluster-2')
  expect(document.body.textContent).not.toContain('cluster-1')
})
