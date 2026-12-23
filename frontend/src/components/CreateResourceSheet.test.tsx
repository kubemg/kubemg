/**
 * @vitest-environment jsdom
 */
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import type { Cluster } from '../api/types'
import { resourceItem } from '../lib/resources'
import { ConfirmProvider } from '../state/ConfirmProvider'
import { CreateResourceSheet } from './CreateResourceSheet'

vi.mock('../state/auth-context', () => ({ useAuth: () => ({ user: { id: 1, role: 'user' } }) }))
afterEach(cleanup)

const settle = () => act(async () => {})
function open() {
  const onClose = vi.fn()
  render(
    <ConfirmProvider>
      <CreateResourceSheet
        cluster={{ id: 1, name: 'edge' } as Cluster}
        item={resourceItem('configmaps')!}
        namespace="shop"
        namespaces={['shop']}
        onClose={onClose}
        onCreated={() => {}}
      />
    </ConfirmProvider>,
  )
  fireEvent.click(screen.getByText('YAML'))
  return onClose
}

it('asks before Escape or Cancel throws a manifest away', async () => {
  const onClose = open()
  fireEvent.change(document.querySelector('textarea')!, { target: { value: 'typed' } })

  fireEvent.keyDown(document.querySelector('textarea')!, { key: 'Escape' })
  await settle()
  expect(onClose).not.toHaveBeenCalled()
  expect(screen.getByText('Discard this manifest?')).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: 'Discard' }))
  await settle()
  expect(onClose).toHaveBeenCalledOnce()
})

it('closes at once when nothing was typed', async () => {
  const onClose = open()
  fireEvent.click(screen.getByText('Cancel'))
  await settle()
  expect(onClose).toHaveBeenCalledOnce()
})
