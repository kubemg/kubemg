import { useMemo, useState } from 'react'
import axios from 'axios'
import {
  createResourceObject,
  errorMessage,
  fetchClusterRoleBindings,
  fetchRoleBindings,
  updateResourceYaml,
} from '../api/client'
import type { ResourceKey } from '../lib/resources'
import { useConfirm } from '../state/confirm-context'
import { Button, CodeBlock, Field, Notice, Select, Sheet, TextInput } from './primitives'
import {
  TEAM_ROLE_TEMPLATES,
  applyCommand,
  buildTeamRole,
  templateRules,
  teamBindingStatus,
  teamGroupName,
  type BindingFact,
  type RoleRule,
  type TeamBindingStatus,
  type TeamRoleManifest,
  type TeamRoleTemplate,
} from '../lib/teamRole'

const list = (value: string) =>
  value
    .split(',')
    .map((part) => part.trim())
    .filter(Boolean)

/**
 * TeamRoleSheet writes the Role and RoleBinding a `custom` group needs on one
 * cluster. It only shows YAML to copy: what the team may do is the cluster's own
 * RBAC, applied by the operator, and KubeMG stores none of it.
 */
const KEY: Record<TeamRoleManifest['kind'], ResourceKey> = {
  Role: 'roles',
  RoleBinding: 'rolebindings',
  ClusterRole: 'clusterroles',
  ClusterRoleBinding: 'clusterrolebindings',
}

const STATE_TEXT: Record<TeamBindingStatus['state'], string> = {
  bound: 'Bound to this role',
  'not-bound': 'Not bound',
  different: 'Bound to a different role',
}

export function TeamRoleSheet({
  clusterId,
  groupName,
  k8sName,
  clusterName,
  initialNamespaces,
  onClose,
}: {
  clusterId: number
  groupName: string
  k8sName: string
  clusterName: string
  /** The grant's own namespaces, offered as the starting point. */
  initialNamespaces: string[]
  onClose: () => void
}) {
  const [template, setTemplate] = useState<TeamRoleTemplate>('shell')
  const [names, setNames] = useState('')
  const [namespaces, setNamespaces] = useState(initialNamespaces.join(', '))
  const [roleName, setRoleName] = useState(`${k8sName || 'team'}-shell`)
  const confirm = useConfirm()
  const [busy, setBusy] = useState(false)
  const [applied, setApplied] = useState<string[]>([])
  const [applyError, setApplyError] = useState<string | null>(null)
  const [status, setStatus] = useState<TeamBindingStatus[] | null>(null)
  const [statusError, setStatusError] = useState<string | null>(null)
  const [rules, setRules] = useState<RoleRule[]>(() => templateRules('shell'))

  function pickTemplate(next: TeamRoleTemplate) {
    setTemplate(next)
    setRules(templateRules(next, list(names)))
    setRoleName(`${k8sName || 'team'}-${next === 'blank' ? 'custom' : next}`)
  }

  function changeNames(value: string) {
    setNames(value)
    setRules(templateRules(template, list(value)))
  }

  function editRule(index: number, patch: Partial<RoleRule>) {
    setRules((current) => current.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)))
  }

  const result = useMemo(
    () => buildTeamRole({ k8sName, roleName, namespaces: list(namespaces), rules }),
    [k8sName, roleName, namespaces, rules],
  )

  /*
   * Apply writes the manifests as the signed-in user, through the same path as
   * the manifest editor: the cluster decides whether this person may create RBAC,
   * and its refusal is shown as it came. KubeMG's agent gets no new right. The
   * Role goes first so the binding never points at nothing, and the first
   * failure stops the rest.
   */
  async function apply() {
    const ok = await confirm({
      eyebrow: clusterName,
      title: `Apply ${result.manifests.length} objects to ${clusterName}`,
      body: `This creates, or updates if it already exists, ${result.manifests
        .map((m) => `${m.kind} ${m.name}${m.namespace ? ` in ${m.namespace}` : ''}`)
        .join(', ')}, as you. The cluster decides whether you may.`,
      confirmLabel: 'Apply',
      tone: 'default',
    })
    if (!ok) return
    setBusy(true)
    setApplyError(null)
    setApplied([])
    const done: string[] = []
    try {
      for (const manifest of result.manifests) {
        const label = `${manifest.kind} ${manifest.name}${manifest.namespace ? ` (${manifest.namespace})` : ''}`
        try {
          await createResourceObject(clusterId, KEY[manifest.kind], manifest.namespace, manifest.yaml)
          done.push(`Created ${label}`)
        } catch (err) {
          if (!axios.isAxiosError(err) || err.response?.status !== 409) throw err
          await updateResourceYaml(clusterId, KEY[manifest.kind], manifest.name, manifest.namespace, manifest.yaml)
          done.push(`Updated ${label}`)
        }
        setApplied([...done])
      }
      await check()
    } catch (err) {
      setApplyError(errorMessage(err, 'The cluster refused the change.'))
    } finally {
      setBusy(false)
    }
  }

  /* The check only reads the cluster's bindings, as the signed-in user, and
     remembers nothing: the answer is as old as the read. */
  async function check() {
    setStatusError(null)
    try {
      const wanted = list(namespaces)
      const facts: BindingFact[] = []
      if (wanted.length === 0) {
        facts.push(...(await fetchClusterRoleBindings(clusterId)))
      } else {
        for (const namespace of wanted) {
          facts.push(...(await fetchRoleBindings(clusterId, namespace)))
        }
      }
      setStatus(teamBindingStatus({ k8sName, roleName, namespaces: wanted }, facts))
    } catch (err) {
      setStatus(null)
      setStatusError(errorMessage(err, 'Could not read the cluster\'s bindings.'))
    }
  }

  return (
    <Sheet
      eyebrow="Custom role"
      title={`${groupName} on ${clusterName}`}
      onClose={onClose}
      width="lg"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={() => void check()} disabled={busy || !k8sName}>
            Check the cluster
          </Button>
          <Button
            type="button"
            variant="primary"
            onClick={() => void apply()}
            disabled={busy || result.manifests.length === 0}
          >
            {busy ? 'Applying…' : 'Apply to the cluster'}
          </Button>
          <Button type="button" variant="ghost" onClick={onClose}>
            Close
          </Button>
        </>
      }
    >
      <Notice tone="info">
        KubeMG only writes this. Apply it to the cluster yourself. The Role is bound to{' '}
        <code>{k8sName ? teamGroupName(k8sName) : 'the group, once it has a Kubernetes name'}</code>.
      </Notice>

      <Field label="Start from" htmlFor="role-template" hint={TEAM_ROLE_TEMPLATES.find((t) => t.key === template)?.hint}>
        <Select
          id="role-template"
          value={template}
          onChange={(event) => pickTemplate(event.target.value as TeamRoleTemplate)}
        >
          {TEAM_ROLE_TEMPLATES.map((t) => (
            <option key={t.key} value={t.key}>
              {t.label}
            </option>
          ))}
        </Select>
      </Field>

      {template !== 'blank' ? (
        <Field
          label="Resource names"
          htmlFor="role-names"
          hint="Comma-separated. Empty means every one in the namespaces."
        >
          <TextInput id="role-names" value={names} onChange={(event) => changeNames(event.target.value)} />
        </Field>
      ) : null}

      <Field
        label="Namespaces"
        htmlFor="role-namespaces"
        hint="Comma-separated. Empty writes a ClusterRole."
      >
        <TextInput id="role-namespaces" value={namespaces} onChange={(event) => setNamespaces(event.target.value)} />
      </Field>

      <Field label="Role name" htmlFor="role-name">
        <TextInput id="role-name" value={roleName} onChange={(event) => setRoleName(event.target.value)} />
      </Field>

      <div className="flex flex-col gap-3">
        <span className="label">Rules</span>
        {rules.map((rule, index) => (
          <div key={index} className="grid grid-cols-2 gap-2 rounded-card border border-line-soft p-3">
            <Field label="API groups" htmlFor={`rule-${index}-groups`} hint='"" is the core group.'>
              <TextInput
                id={`rule-${index}-groups`}
                value={rule.apiGroups.map((g) => (g === '' ? '""' : g)).join(', ')}
                onChange={(event) =>
                  editRule(index, { apiGroups: list(event.target.value).map((g) => (g === '""' ? '' : g)) })
                }
              />
            </Field>
            <Field label="Resources" htmlFor={`rule-${index}-resources`}>
              <TextInput
                id={`rule-${index}-resources`}
                value={rule.resources.join(', ')}
                onChange={(event) => editRule(index, { resources: list(event.target.value) })}
              />
            </Field>
            <Field label="Verbs" htmlFor={`rule-${index}-verbs`}>
              <TextInput
                id={`rule-${index}-verbs`}
                value={rule.verbs.join(', ')}
                onChange={(event) => editRule(index, { verbs: list(event.target.value) })}
              />
            </Field>
            <Field label="Names" htmlFor={`rule-${index}-names`}>
              <TextInput
                id={`rule-${index}-names`}
                value={rule.resourceNames.join(', ')}
                onChange={(event) => editRule(index, { resourceNames: list(event.target.value) })}
              />
            </Field>
            <div className="col-span-2 flex justify-end">
              <Button
                type="button"
                variant="ghost"
                onClick={() => setRules((current) => current.filter((_, i) => i !== index))}
              >
                Remove rule
              </Button>
            </div>
          </div>
        ))}
        <div>
          <Button
            type="button"
            variant="ghost"
            onClick={() =>
              setRules((current) => [...current, { apiGroups: [''], resources: [], verbs: [], resourceNames: [] }])
            }
          >
            Add a rule
          </Button>
        </div>
      </div>

      {result.errors.map((message) => (
        <Notice key={message} tone="error">
          {message}
        </Notice>
      ))}
      {result.warnings.map((warning) => (
        <Notice key={warning.code} tone="warn">
          {warning.message}
        </Notice>
      ))}

      {applied.map((line) => (
        <Notice key={line} tone="ok">
          {line}
        </Notice>
      ))}
      {applyError ? <Notice tone="error">{applyError}</Notice> : null}
      {statusError ? <Notice tone="error">{statusError}</Notice> : null}
      {status
        ? status.map((row) => (
            <Notice key={row.namespace} tone={row.state === 'bound' ? 'ok' : row.state === 'different' ? 'warn' : 'info'}>
              {row.namespace ? row.namespace : 'Cluster-wide'}: {STATE_TEXT[row.state]}
              {row.others.length > 0 ? ` (${row.others.join(', ')})` : ''}
            </Notice>
          ))
        : null}

      {result.yaml ? (
        <>
          <CodeBlock label="Role and binding" value={result.yaml} />
          <CodeBlock label="Apply it" value={applyCommand()} />
        </>
      ) : null}
    </Sheet>
  )
}
