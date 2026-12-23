/**
 * @vitest-environment jsdom
 */
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import type { Cluster, Pod } from '../api/types'
import { PodLogView } from './PodPanels'
import { WorkloadLogView } from './WorkloadLogView'

/*
 * A followed log is often followed because the container is about to die. What
 * it said has to stay on screen after it has, as it does under `kubectl logs -f`.
 */

const api = vi.hoisted(() => ({ fetchPodLogs: vi.fn(), fetchWorkloadPods: vi.fn() }))
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()),
  ...api,
}))

const cluster = { id: 1, name: 'edge' } as Cluster
const pod = (name: string) =>
  ({ name, namespace: 'shop', phase: 'Running', containers: [{ name: 'app' }] }) as unknown as Pod
const line = (text: string) => `2026-03-01T10:00:00Z ${text}\n`
const settle = () => act(async () => void (await new Promise((resolve) => setTimeout(resolve, 10))))
const shown = () => document.body.textContent

let running: string[]
let stream: ReadableStreamDefaultController<Uint8Array>

beforeEach(() => {
  Element.prototype.scrollIntoView = () => {}
  running = ['web-old']
  api.fetchWorkloadPods.mockImplementation(async () => ({
    pods: running.map(pod),
    namespace: 'shop',
    containers: ['app'],
  }))
  api.fetchPodLogs.mockImplementation(async (_cluster: number, _namespace: string, name: string) => {
    if (!running.includes(name)) throw new Error('gone')
    return line(`read from ${name}`)
  })
  vi.stubGlobal('fetch', async () =>
    new Response(new ReadableStream<Uint8Array>({ start: (controller) => void (stream = controller) })),
  )
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const say = (text: string) => act(async () => stream.enqueue(new TextEncoder().encode(line(text))))

async function openWorkload() {
  render(<WorkloadLogView cluster={cluster} kind="deployments" name="web" namespace="shop" label="Deployment" />)
  await settle()
}

it('reloads from the pods a rollout left running', async () => {
  await openWorkload()
  expect(shown()).toContain('read from web-old')
  running = ['web-new']
  fireEvent.click(screen.getByText('Reload'))
  await settle()
  expect(shown()).toContain('read from web-new')
})

it('keeps what was read when the pods cannot be found again', async () => {
  await openWorkload()
  api.fetchWorkloadPods.mockRejectedValue(new Error('no'))
  fireEvent.click(screen.getByText('Reload'))
  await settle()
  expect(shown()).toContain('read from web-old')
  expect(shown()).toContain('Could not find')
})

it('keeps the last words of pods that ended while they were followed', async () => {
  await openWorkload()
  fireEvent.click(screen.getByText(/^Follow 1/))
  await settle()
  await say('panic: out of memory')
  running = []
  await act(async () => stream.close())
  await settle()
  expect(shown()).toContain('panic: out of memory')
})

it('keeps a followed pod’s lines when following is stopped', async () => {
  render(<PodLogView cluster={cluster} pod={pod('web-old')} container="app" />)
  await settle()
  fireEvent.click(screen.getByText('Follow'))
  await settle()
  await say('ERROR seen a while ago')
  fireEvent.click(screen.getByText('Stop following'))
  await settle()
  expect(shown()).toContain('ERROR seen a while ago')
})
