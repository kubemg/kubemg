// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { GroupMappingEditor } from './GroupMappingEditor'
import type { SSOProvider } from '../api/types'
import { ConfirmProvider } from '../state/ConfirmProvider'

vi.mock('../api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../api/client')>()),
  fetchSSOMappings: vi.fn().mockResolvedValue([]),
  fetchGroups: vi.fn().mockResolvedValue([]),
}))

const provider = { id: 1, name: 'Okta', protocol: 'oidc', enabled: true } as unknown as SSOProvider

describe('GroupMappingEditor', () => {
  afterEach(cleanup)

  // A rule's Kubernetes role is a direct grant with no group behind it, and the
  // custom role only means something as a group's grant, so the form does not
  // offer it: the server would refuse it, and a choice that can only fail is a
  // trap.
  it('offers view, edit and cluster-admin as a rule\'s role, and not custom', async () => {
    render(
      <ConfirmProvider>
        <GroupMappingEditor provider={provider} onClose={() => {}} />
      </ConfirmProvider>,
    )
    fireEvent.click(await screen.findByRole('button', { name: /Add rule/ }))
    const select = (await screen.findByLabelText(/Kubernetes role/i)) as HTMLSelectElement
    const labels = Array.from(select.options).map((option) => option.text)
    expect(labels).toEqual(['None', 'View', 'Edit', 'Cluster admin'])
  })
})
