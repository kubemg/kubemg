/**
 * @vitest-environment jsdom
 */
import type { ReactNode } from 'react'
import { cleanup, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { MachineAccounts } from '../../pages/MachineAccounts'
import { ConfirmProvider } from '../../state/ConfirmProvider'
import { ResultProvider } from '../../state/ResultProvider'
import { ClustersContext } from '../../state/clusters-context'
import { AlarmSettingsPanel } from './AlarmSettingsPanel'
import { AuditForwardingPanel } from './AuditForwardingPanel'
import { GuardrailSettingsPanel } from './GuardrailSettingsPanel'
import { HelmRepositoriesPanel } from './HelmRepositoriesPanel'

vi.mock('../../api/client', async (original) => {
  const actual = await original<typeof import('../../api/client')>()
  return {
    ...actual,
    fetchAlarmChannels: () => Promise.resolve({ channels: [] }),
    fetchAlarmRules: () =>
      Promise.resolve({
        rules: [],
        triggers: [],
        severities: [],
        suggested_reasons: [],
        cluster_events_available: false,
        dispatcher_running: false,
      }),
    fetchGuardrailPolicies: () => Promise.resolve({ policies: [], enforcing: 0 }),
    fetchGuardrailTemplates: () => Promise.resolve([]),
    fetchHelmRepositories: () => Promise.resolve({ repositories: [] }),
    fetchAuditForwarders: () => Promise.resolve({ forwarders: [] }),
    fetchMachineAccounts: () => Promise.resolve([]),
    fetchClusters: () => Promise.resolve([]),
  }
})

afterEach(cleanup)

const noClusters = {
  clusters: [],
  loading: false,
  error: null,
  selected: null,
  select: () => {},
  reload: () => Promise.resolve(),
}

function wrap(children: ReactNode) {
  return (
    <ResultProvider>
      <ConfirmProvider>{children}</ConfirmProvider>
    </ResultProvider>
  )
}

/*
 * Each panel shows an EmptyState when its list is empty. The title must match
 * the console's convention: no trailing period, sentence case.
 */
describe('Empty state titles', () => {
  it('alarm channels panel: no channels', async () => {
    render(wrap(<AlarmSettingsPanel clusters={[]} />))
    expect(await screen.findByText('No channels yet')).toBeTruthy()
  })

  it('alarm rules panel: no channels → prompt to add one first', async () => {
    render(wrap(<AlarmSettingsPanel clusters={[]} />))
    expect(await screen.findByText('Add a channel first')).toBeTruthy()
  })

  it('guardrails panel: no policies', async () => {
    render(wrap(<GuardrailSettingsPanel clusters={[]} />))
    expect(await screen.findByText('No guardrails yet')).toBeTruthy()
  })

  it('helm repositories panel: no repos', async () => {
    render(wrap(<HelmRepositoriesPanel />))
    expect(await screen.findByText('No repositories configured')).toBeTruthy()
  })

  it('audit forwarding panel: no destinations', async () => {
    render(wrap(<AuditForwardingPanel />))
    expect(await screen.findByText('No destinations')).toBeTruthy()
  })

  it('machine accounts page: no accounts', async () => {
    render(
      <MemoryRouter>
        <ClustersContext.Provider value={noClusters}>
          {wrap(<MachineAccounts />)}
        </ClustersContext.Provider>
      </MemoryRouter>,
    )
    expect(await screen.findByText('No machine accounts')).toBeTruthy()
  })
})
