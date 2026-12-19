// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { AxiosError } from 'axios'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TeamRoleSheet } from './TeamRoleSheet'
import { ConfirmProvider } from '../state/ConfirmProvider'
import * as client from '../api/client'

vi.mock('../api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../api/client')>()),
  createResourceObject: vi.fn(),
  updateResourceYaml: vi.fn(),
  fetchRoleBindings: vi.fn(),
  fetchClusterRoleBindings: vi.fn(),
}))

function status(code: number, error: string) {
  const err = new AxiosError('x')
  err.response = { status: code, data: { error } } as never
  return err
}

function open(k8sName = 'sdl', namespaces = ['payments']) {
  return render(
    <ConfirmProvider>
    <TeamRoleSheet
      clusterId={7}
      groupName="SDL team"
      k8sName={k8sName}
      clusterName="prod-eu"
      initialNamespaces={namespaces}
      onClose={() => {}}
    />
    </ConfirmProvider>,
  )
}

describe('TeamRoleSheet', () => {
  afterEach(cleanup)
  beforeEach(() => vi.resetAllMocks())

  it('shows the Role and the binding to the team name, and the apply line', () => {
    open()
    expect(screen.getByText(/kind: RoleBinding/)).toBeTruthy()
    expect(screen.getAllByText(/name: kubemg:g:sdl/).length).toBeGreaterThan(0)
    expect(screen.getByText('kubectl apply -f team-role.yaml')).toBeTruthy()
  })

  it('warns about a shell into every pod until the pods are named', () => {
    open()
    expect(screen.getByText(/pods\/exec without resource names/)).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Resource names'), { target: { value: 'sdl-api-0' } })
    expect(screen.queryByText(/pods\/exec without resource names/)).toBeNull()
    expect(screen.getByText(/Pod names change when a Deployment restarts them/)).toBeTruthy()
  })

  it('writes nothing for a group with no Kubernetes name, and says why', () => {
    open('')
    expect(screen.getByText(/no Kubernetes name yet/)).toBeTruthy()
    expect(screen.queryByText(/kind: Role/)).toBeNull()
  })

  it('writes a ClusterRole when no namespace is chosen', () => {
    open('sdl', [])
    expect(screen.getByText(/kind: ClusterRoleBinding/)).toBeTruthy()
  })

  it('creates the Role before its binding, as the signed-in user, and stops at a refusal', async () => {
    vi.mocked(client.createResourceObject).mockResolvedValueOnce({} as never).mockRejectedValueOnce(status(403, 'rolebindings is forbidden'))
    vi.mocked(client.fetchRoleBindings).mockResolvedValue([])
    open()
    fireEvent.click(screen.getByRole('button', { name: 'Apply to the cluster' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Apply' }))
    expect(await screen.findByText(/rolebindings is forbidden/)).toBeTruthy()
    const kinds = vi.mocked(client.createResourceObject).mock.calls.map((call) => call[1])
    expect(kinds).toEqual(['roles', 'rolebindings'])
    expect(screen.getByText(/Created Role sdl-shell/)).toBeTruthy()
  })

  it('updates an object that already exists instead of failing', async () => {
    vi.mocked(client.createResourceObject).mockRejectedValue(status(409, 'exists'))
    vi.mocked(client.updateResourceYaml).mockResolvedValue({} as never)
    vi.mocked(client.fetchRoleBindings).mockResolvedValue([])
    open()
    fireEvent.click(screen.getByRole('button', { name: 'Apply to the cluster' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(client.updateResourceYaml).toHaveBeenCalledTimes(2))
    expect(await screen.findByText(/Updated RoleBinding sdl-shell/)).toBeTruthy()
  })

  it('reports bound, not bound and different from what the cluster says', async () => {
    vi.mocked(client.fetchRoleBindings).mockResolvedValue([
      {
        name: 'x',
        namespace: 'payments',
        created_at: '',
        role_kind: 'ClusterRole',
        role_name: 'edit',
        subjects: [{ kind: 'Group', name: 'kubemg:g:sdl' }],
        subject_count: 1,
      },
    ])
    open('sdl', ['payments'])
    fireEvent.click(screen.getByRole('button', { name: 'Check the cluster' }))
    expect(await screen.findByText(/Bound to a different role/)).toBeTruthy()
    expect(screen.getByText(/ClusterRole edit/)).toBeTruthy()
  })
})
