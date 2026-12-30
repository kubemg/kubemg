import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Link } from 'react-router'
import { Plus, Timer, UsersRound } from 'lucide-react'
import {
  assignPermission,
  errorMessage,
  fetchGroups,
  fetchPermissions,
  fetchUsers,
  revokePermission,
} from '../api/client'
import type { Cluster, Group, K8sRole, Permission, SubjectType, User } from '../api/types'
import { AppShell } from '../components/AppShell'
import { TeamRoleSheet } from '../components/TeamRoleSheet'
import { formatInstant } from '../lib/time'
import {
  Avatar,
  Button,
  DetailList,
  EmptyState,
  EnvironmentTag,
  Field,
  Notice,
  Segmented,
  Select,
  Sheet,
  TextInput,
} from '../components/primitives'
import { useClusters } from '../state/clusters-context'
import { useConfirm } from '../state/confirm-context'
import { useUrlText } from '../lib/urlState'
import { DOCS } from '../lib/docs'

const K8S_ROLES: K8sRole[] = ['cluster-admin', 'edit', 'view', 'custom']

/* cluster-admin is the only grant that can wreck a cluster, so it is the only
   one that reads as a warning. */
const ROLE_STYLE: Record<string, string> = {
  'cluster-admin': 'border-danger/40 bg-danger-soft text-danger',
  edit: 'border-accent/40 bg-accent-soft text-accent',
  view: 'border-ok/40 bg-ok-soft text-ok',
  custom: 'border-line bg-surface text-muted',
}

/** A row of the matrix: one user or one group. */
interface Subject {
  type: SubjectType
  id: number
  name: string
  detail: string
}

function cellKey(subjectId: number, clusterId: number) {
  return `${subjectId}:${clusterId}`
}

export function PermissionsMatrix() {
  const { clusters } = useClusters()
  // Which matrix is showing is part of the address, so a link opens on it.
  const [tabParam, setTabParam] = useUrlText('subjects', 'user')
  const tab: SubjectType = tabParam === 'group' ? 'group' : 'user'
  const setTab = (next: SubjectType) => setTabParam(next)
  const [users, setUsers] = useState<User[]>([])
  const [groups, setGroups] = useState<Group[]>([])
  const [permissions, setPermissions] = useState<Permission[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [editing, setEditing] = useState<{ subject: Subject; cluster: Cluster } | null>(null)

  const load = useCallback(async () => {
    try {
      const [matrix, nextUsers, nextGroups] = await Promise.all([
        fetchPermissions(),
        fetchUsers(),
        fetchGroups(),
      ])
      setPermissions([...matrix.user_permissions, ...matrix.group_permissions])
      setUsers(nextUsers)
      setGroups(nextGroups)
      setError(null)
    } catch (err) {
      setError(errorMessage(err, 'Could not load the permission matrix.'))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const subjects: Subject[] =
    tab === 'user'
      ? users.map((user) => ({
          type: 'user',
          id: user.id,
          name: user.username,
          detail: user.is_active ? user.system_role : `${user.system_role} · disabled`,
        }))
      : groups.map((group) => ({
          type: 'group',
          id: group.id,
          name: group.name,
          detail: `${group.member_ids.length} ${group.member_ids.length === 1 ? 'member' : 'members'}`,
        }))

  /*
   * A subject can now hold more than one grant per cluster — the standing one an
   * administrator wrote, and a time-bound elevation an approved request activated.
   * The two are kept apart rather than one overwriting the other: this page edits
   * standing access, so a cell must show and edit *that*, while an elevation is a
   * separate fact the cell reports and the access requests page governs.
   *
   * Collapsing them would be the worst of both — the cell would sometimes edit a
   * temporary grant, and an elevation would read as though somebody had granted it
   * permanently.
   */
  const granted = new Map<string, Permission>()
  const elevated = new Map<string, Permission>()
  for (const permission of permissions) {
    if (permission.subject_type !== tab) continue
    const key = cellKey(permission.subject_id, permission.cluster_id)
    if (permission.source === 'jit') {
      elevated.set(key, permission)
      continue
    }
    granted.set(key, permission)
  }

  const agentClusters = clusters.filter((cluster) => cluster.connection_mode === 'agent').length
  const directClusters = clusters.length - agentClusters

  // A cluster whose own RBAC can actually be read, for the link below the
  // matrix. Only an agent cluster with a live tunnel has one to read through, so
  // a fleet without one gets no link rather than a link to a refusal.
  const rbacCluster =
    clusters.find((cluster) => cluster.connection_mode === 'agent' && cluster.agent_attached) ??
    null

  return (
    <AppShell
      title="Permissions"
      docs={DOCS.pages.permissions}
    >
      <div className="flex min-w-0 flex-col gap-4">
        {error ? <Notice tone="error">{error}</Notice> : null}

        {directClusters > 0 ? (
          <Notice tone="warn">
            <strong className="font-semibold">
              {directClusters === clusters.length
                ? 'Direct mode: roles are not applied.'
                : `${directClusters} of these clusters use direct mode: roles are not applied there.`}
            </strong>{' '}
            Grants govern kubemg only.
          </Notice>
        ) : null}

        <div className="flex flex-wrap items-center gap-3">
          <Segmented<SubjectType>
            ariaLabel="Subject kind"
            value={tab}
            onChange={setTab}
            options={[
              { value: 'user', label: 'Users', count: users.length },
              { value: 'group', label: 'Groups', count: groups.length },
            ]}
          />
        </div>

        {rbacCluster ? (
          <Link
            to={`/clusters/${rbacCluster.id}/explore/clusterroles`}
            className="text-meta text-accent hover:underline"
          >
            Read what {rbacCluster.name} itself binds
          </Link>
        ) : null}

        {clusters.length === 0 || subjects.length === 0 ? (
          <div className="card">
            <EmptyState
              title={
                clusters.length === 0 ? 'No clusters' : tab === 'user' ? 'No users' : 'No groups'
              }
            />
          </div>
        ) : (
          <div className="card min-w-0 overflow-hidden">
            {/* The matrix is the one place a sideways scroll is right: cluster
                columns grow with the fleet. */}
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-body">
                <thead>
                  <tr>
                    <th
                      scope="col"
                      className="sticky left-0 z-2 min-w-[200px] border-b border-line bg-raised px-5 py-3 text-left align-bottom text-body font-semibold text-fg"
                    >
                      {tab === 'user' ? 'User' : 'Group'}
                    </th>
                    {clusters.map((cluster) => (
                      <th
                        key={cluster.id}
                        scope="col"
                        className="min-w-[150px] border-b border-l border-line border-l-line-soft bg-raised px-3 py-3 text-left align-bottom"
                      >
                        <span className="block truncate font-data text-body font-semibold text-fg">
                          {cluster.name}
                        </span>
                        <span className="mt-1 flex items-center gap-1.5">
                          <EnvironmentTag environment={cluster.environment} />
                          <span className="font-data text-meta text-faint">
                            {cluster.connection_mode}
                          </span>
                        </span>
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {subjects.map((subject) => (
                    <tr key={subject.id} className="border-t border-line-soft">
                      <th
                        scope="row"
                        className="sticky left-0 z-1 max-w-[260px] bg-surface px-5 py-3 text-left font-normal"
                      >
                        <span className="flex min-w-0 items-center gap-2.5">
                          {tab === 'user' ? (
                            <Avatar name={subject.name} />
                          ) : (
                            <span
                              aria-hidden="true"
                              className="grid size-8 shrink-0 place-items-center rounded-full border border-line-soft bg-raised text-muted"
                            >
                              <UsersRound className="size-4" />
                            </span>
                          )}
                          <span className="min-w-0">
                            <span className="block truncate font-data font-semibold text-fg">
                              {subject.name}
                            </span>
                            <span className="block truncate text-meta text-muted">
                              {subject.detail}
                            </span>
                          </span>
                        </span>
                      </th>
                      {clusters.map((cluster) => {
                        const key = cellKey(subject.id, cluster.id)
                        const permission = granted.get(key)
                        const temporary = elevated.get(key)
                        return (
                          <td key={cluster.id} className="border-l border-line-soft p-1.5">
                            <button
                              type="button"
                              onClick={() => setEditing({ subject, cluster })}
                              title={`Edit ${subject.name}'s access to ${cluster.name}`}
                              className="group/cell w-full rounded-control border border-transparent px-2 py-1.5 text-left transition-colors hover:border-accent-line hover:bg-raised"
                            >
                              {permission ? (
                                <>
                                  <span
                                    className={`inline-flex rounded-full border px-2 py-px text-meta font-medium ${
                                      ROLE_STYLE[permission.k8s_role] ?? ROLE_STYLE.view
                                    }`}
                                  >
                                    {permission.k8s_role}
                                  </span>
                                  <span className="mt-1 block truncate text-meta text-muted">
                                    {permission.namespaces.length > 0
                                      ? permission.namespaces.join(', ')
                                      : 'all namespaces'}
                                  </span>
                                </>
                              ) : (
                                // An empty cell says what clicking it does, but
                                // only under the pointer: a matrix of "Grant"
                                // words would read as a form nobody filled in.
                                <>
                                  <span className="text-body text-faint group-hover/cell:hidden group-focus-visible/cell:hidden">
                                    -
                                  </span>
                                  <span className="hidden items-center gap-1 text-body font-medium text-accent group-hover/cell:inline-flex group-focus-visible/cell:inline-flex">
                                    <Plus aria-hidden="true" className="size-3.5" />
                                    Grant
                                  </span>
                                </>
                              )}
                              {/* An elevation in force, marked rather than merged:
                                  it ends by itself and is not this page's to edit. */}
                              {temporary ? (
                                <span
                                  className="mt-1 flex items-center gap-1 text-meta text-warn"
                                  title={`Temporary ${temporary.k8s_role} until ${
                                    temporary.expires_at
                                      ? formatInstant(temporary.expires_at)
                                      : 'its window ends'
                                  } - granted by an approved access request.`}
                                >
                                  <Timer aria-hidden="true" className="size-3 shrink-0" />
                                  <span className="truncate font-data">
                                    +{temporary.k8s_role}
                                  </span>
                                </span>
                              ) : null}
                            </button>
                          </td>
                        )
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {loading ? <p className="text-body text-muted">Loading…</p> : null}

      </div>

      {editing ? (
        <GrantSheet
          subject={editing.subject}
          cluster={editing.cluster}
          current={granted.get(cellKey(editing.subject.id, editing.cluster.id)) ?? null}
          k8sName={
            editing.subject.type === 'group'
              ? (groups.find((group) => group.id === editing.subject.id)?.k8s_name ?? '')
              : ''
          }
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null)
            await load()
          }}
        />
      ) : null}
    </AppShell>
  )
}

function GrantSheet({
  subject,
  cluster,
  current,
  k8sName,
  onClose,
  onSaved,
}: {
  subject: Subject
  cluster: Cluster
  current: Permission | null
  /** The group's Kubernetes name; empty for a user or a group that has none. */
  k8sName: string
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const [role, setRole] = useState<K8sRole>((current?.k8s_role as K8sRole) ?? 'view')
  // custom asserts only a group's team name, so it is offered for a group on an
  // agent cluster, and (so an existing one can be read) where it is already held.
  const [roleHelper, setRoleHelper] = useState(false)
  const customAllowed =
    (subject.type === 'group' && cluster.connection_mode === 'agent') || current?.k8s_role === 'custom'
  const [namespaces, setNamespaces] = useState(current?.namespaces.join(', ') ?? '')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const confirm = useConfirm()

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await assignPermission({
        subject_type: subject.type,
        subject_id: subject.id,
        cluster_id: cluster.id,
        k8s_role: role,
        namespaces: namespaces
          .split(',')
          .map((value) => value.trim())
          .filter(Boolean),
      })
      await onSaved()
    } catch (err) {
      setError(errorMessage(err, 'Could not save the permission.'))
      setBusy(false)
    }
  }

  async function revoke() {
    const ok = await confirm({
      eyebrow: cluster.name,
      title: `Revoke ${subject.name}'s access`,
      body: `${subject.name} loses ${current?.k8s_role ?? 'its grant'} on ${cluster.name} now. Kubeconfigs issued under this grant stop being accepted at their next call.`,
      confirmLabel: 'Revoke',
      tone: 'danger',
    })
    if (!ok) return
    setBusy(true)
    setError(null)
    try {
      await revokePermission(subject.type, subject.id, cluster.id)
      await onSaved()
    } catch (err) {
      setError(errorMessage(err, 'Could not revoke the permission.'))
      setBusy(false)
    }
  }

  return (
    <>
    <Sheet
      eyebrow={current ? 'Edit access' : 'Grant access'}
      title={`${subject.name} → ${cluster.name}`}
      onClose={onClose}
      onSubmit={save}
      footer={
        <>
          {current ? (
            <Button type="button" variant="danger" onClick={revoke} disabled={busy} className="mr-auto">
              Revoke
            </Button>
          ) : null}
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? 'Saving…' : current ? 'Save grant' : 'Grant access'}
          </Button>
        </>
      }
    >
      <DetailList
        columns={2}
        rows={[
          { term: subject.type === 'user' ? 'User' : 'Group', value: subject.name },
          { term: 'Cluster', value: cluster.name },
        ]}
      />

      <Field
        label="Kubernetes role"
        htmlFor="k8s_role"
        hint={
          customAllowed
            ? 'cluster-admin has full control. custom: only what the cluster binds.'
            : 'cluster-admin grants full control of the cluster.'
        }
      >
        <Select
          id="k8s_role"
          value={role}
          onChange={(event) => setRole(event.target.value as K8sRole)}
        >
          {K8S_ROLES.filter((value) => value !== 'custom' || customAllowed).map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
      {role === 'custom' && subject.type === 'group' ? (
          <div className="mt-2">
            <Button type="button" variant="ghost" onClick={() => setRoleHelper(true)}>
              Custom role: generate the Role to apply
            </Button>
          </div>
        ) : null}
      </Field>

      <Field
        label="Namespaces"
        htmlFor="namespaces"
        hint="Comma-separated. Leave empty for every namespace the role allows."
      >
        <TextInput
          id="namespaces"
          placeholder="team-a, team-b"
          value={namespaces}
          onChange={(event) => setNamespaces(event.target.value)}
        />
      </Field>

      {subject.type === 'group' ? (
        <Notice tone="info">Every member of {subject.name} inherits this grant.</Notice>
      ) : null}

      {error ? <Notice tone="error">{error}</Notice> : null}
    </Sheet>
    {roleHelper ? (
      <TeamRoleSheet
        clusterId={cluster.id}
        groupName={subject.name}
        k8sName={k8sName}
        clusterName={cluster.name}
        initialNamespaces={namespaces
          .split(',')
          .map((value) => value.trim())
          .filter(Boolean)}
        onClose={() => setRoleHelper(false)}
      />
    ) : null}
    </>
  )
}
