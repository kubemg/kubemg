/*
 * teamRole builds the Role (or ClusterRole) and the binding that give a team
 * group what a `custom` grant leaves out. It only writes YAML. Nothing here
 * talks to a cluster: what a team may do is decided by the cluster's own RBAC,
 * and KubeMG keeps no copy of it. The text it produces is what an operator
 * copies, or sends through the manifest editor as themselves.
 */

export type TeamRoleTemplate = 'shell' | 'logs' | 'restart' | 'blank'

/** One RBAC rule, as the form edits it. */
export interface RoleRule {
  apiGroups: string[]
  resources: string[]
  verbs: string[]
  resourceNames: string[]
}

export interface TeamRoleInput {
  /** The group's Kubernetes name: the team is `kubemg:g:<k8sName>`. */
  k8sName: string
  /** Name of the Role and of its binding. */
  roleName: string
  /** One Role and RoleBinding per namespace. Empty means a ClusterRole. */
  namespaces: string[]
  rules: RoleRule[]
}

export interface TeamRoleWarning {
  code:
    | 'wildcard'
    | 'secrets'
    | 'privilege'
    | 'exec-any-pod'
    | 'random-pod-names'
    | 'cluster-wide'
    | 'no-rules'
  message: string
}

export interface TeamRoleManifest {
  kind: 'Role' | 'RoleBinding' | 'ClusterRole' | 'ClusterRoleBinding'
  name: string
  namespace?: string
  yaml: string
}

export interface TeamRoleResult {
  errors: string[]
  warnings: TeamRoleWarning[]
  manifests: TeamRoleManifest[]
  /** Every manifest in one document, in the order to apply them. */
  yaml: string
}

export const TEAM_ROLE_TEMPLATES: { key: TeamRoleTemplate; label: string; hint: string }[] = [
  {
    key: 'shell',
    label: 'Shell into named workloads',
    hint: 'Open a shell in the pods you name, and read nothing else.',
  },
  { key: 'logs', label: 'Read logs only', hint: 'See pods and their logs in the namespaces you choose.' },
  {
    key: 'restart',
    label: 'Restart named deployments',
    hint: 'Roll the Deployments you name, and see them. Nothing else changes.',
  },
  { key: 'blank', label: 'Blank', hint: 'Start with no rules and add your own.' },
]

/** The rules a template starts from. `names` are the workloads the team may act on. */
export function templateRules(template: TeamRoleTemplate, names: string[] = []): RoleRule[] {
  const resourceNames = names.filter(Boolean)
  switch (template) {
    case 'shell':
      // kubectl exec reads the pod first, then opens the exec stream.
      return [
        { apiGroups: [''], resources: ['pods'], verbs: ['get'], resourceNames },
        { apiGroups: [''], resources: ['pods/exec'], verbs: ['create'], resourceNames },
      ]
    case 'logs':
      return [
        { apiGroups: [''], resources: ['pods'], verbs: ['get', 'list'], resourceNames },
        { apiGroups: [''], resources: ['pods/log'], verbs: ['get'], resourceNames },
      ]
    case 'restart':
      // `kubectl rollout restart` patches the pod template's annotation.
      return [
        { apiGroups: ['apps'], resources: ['deployments'], verbs: ['get', 'list', 'patch'], resourceNames },
      ]
    case 'blank':
      return []
  }
}

const DNS_LABEL = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/
// A Role name may hold dots and colons as well as a label's characters.
const OBJECT_NAME = /^[a-z0-9]([-a-z0-9.:]{0,251}[a-z0-9])?$/

const PRIVILEGE_VERBS = ['escalate', 'bind', 'impersonate']

/** warningsFor says what is risky in a set of rules. A clean set says nothing. */
export function warningsFor(input: Pick<TeamRoleInput, 'namespaces' | 'rules'>): TeamRoleWarning[] {
  const out: TeamRoleWarning[] = []
  const rules = input.rules
  if (rules.length === 0) {
    out.push({ code: 'no-rules', message: 'The role has no rules, so the team can do nothing with it.' })
  }
  if (
    rules.some((r) => [...r.apiGroups, ...r.resources, ...r.verbs].some((value) => value === '*'))
  ) {
    out.push({
      code: 'wildcard',
      message: 'A wildcard (*) in an API group, resource or verb grants more than it appears to, and grows as the cluster does.',
    })
  }
  if (rules.some((r) => r.resources.some((value) => value === 'secrets' || value === '*'))) {
    out.push({
      code: 'secrets',
      message: 'This role reaches Secrets. Anyone on the team can read every Secret it covers.',
    })
  }
  const privileged = rules.flatMap((r) => r.verbs).filter((verb) => PRIVILEGE_VERBS.includes(verb))
  if (privileged.length > 0) {
    out.push({
      code: 'privilege',
      message: `The verb ${[...new Set(privileged)].join(', ')} lets the team widen its own access. Leave it out unless that is the point.`,
    })
  }
  if (
    rules.some(
      (r) =>
        r.resourceNames.length === 0 &&
        r.resources.some((value) => value === 'pods/exec' || value === 'pods/attach' || value === '*') &&
        r.verbs.some((verb) => verb === 'create' || verb === '*'),
    )
  ) {
    out.push({
      code: 'exec-any-pod',
      message: 'pods/exec without resource names opens a shell in every pod the role covers. Name the pods, or keep the namespace small.',
    })
  }
  const podNames = rules.some(
    (r) =>
      r.resourceNames.length > 0 &&
      r.resources.some((value) => value === 'pods' || value.startsWith('pods/')),
  )
  if (podNames) {
    out.push({
      code: 'random-pod-names',
      message: 'Pod names change when a Deployment restarts them. Give the app its own namespace, or use pods with stable names.',
    })
  }
  if (input.namespaces.length === 0 && rules.length > 0) {
    out.push({
      code: 'cluster-wide',
      message: 'With no namespace chosen this is a ClusterRole, bound cluster-wide. The grant\'s own namespace list still limits what KubeMG lets the team reach.',
    })
  }
  return out
}

/** validate returns what is wrong with the input, in words, before any YAML is made. */
export function validate(input: TeamRoleInput): string[] {
  const errors: string[] = []
  if (!DNS_LABEL.test(input.k8sName)) {
    errors.push('The group has no Kubernetes name yet, so no cluster can bind a role to it.')
  }
  if (!OBJECT_NAME.test(input.roleName)) {
    errors.push('The role name must be lowercase letters, digits, "-", "." or ":", starting and ending with a letter or digit.')
  }
  for (const namespace of input.namespaces) {
    if (!DNS_LABEL.test(namespace)) errors.push(`"${namespace}" is not a valid namespace name.`)
  }
  input.rules.forEach((rule, index) => {
    const at = `Rule ${index + 1}`
    if (rule.resources.length === 0) errors.push(`${at} names no resources.`)
    if (rule.verbs.length === 0) errors.push(`${at} names no verbs.`)
    if (rule.apiGroups.length === 0) errors.push(`${at} names no API group (use "" for the core group).`)
  })
  return errors
}

const PLAIN = /^[A-Za-z0-9][A-Za-z0-9._/:-]*$/

function scalar(value: string): string {
  return PLAIN.test(value) ? value : JSON.stringify(value)
}

function flow(values: string[]): string {
  return `[${values.map((value) => JSON.stringify(value)).join(', ')}]`
}

function ruleYaml(rule: RoleRule): string[] {
  const lines = [
    `  - apiGroups: ${flow(rule.apiGroups)}`,
    `    resources: ${flow(rule.resources)}`,
    `    verbs: ${flow(rule.verbs)}`,
  ]
  if (rule.resourceNames.length > 0) lines.push(`    resourceNames: ${flow(rule.resourceNames)}`)
  return lines
}

function roleYaml(kind: 'Role' | 'ClusterRole', name: string, namespace: string | undefined, rules: RoleRule[]): string {
  const lines = [
    'apiVersion: rbac.authorization.k8s.io/v1',
    `kind: ${kind}`,
    'metadata:',
    `  name: ${scalar(name)}`,
  ]
  if (namespace) lines.push(`  namespace: ${scalar(namespace)}`)
  lines.push(rules.length === 0 ? 'rules: []' : 'rules:')
  for (const rule of rules) lines.push(...ruleYaml(rule))
  return lines.join('\n') + '\n'
}

function bindingYaml(
  kind: 'RoleBinding' | 'ClusterRoleBinding',
  roleKind: 'Role' | 'ClusterRole',
  name: string,
  namespace: string | undefined,
  team: string,
): string {
  const lines = [
    'apiVersion: rbac.authorization.k8s.io/v1',
    `kind: ${kind}`,
    'metadata:',
    `  name: ${scalar(name)}`,
  ]
  if (namespace) lines.push(`  namespace: ${scalar(namespace)}`)
  lines.push(
    'roleRef:',
    '  apiGroup: rbac.authorization.k8s.io',
    `  kind: ${roleKind}`,
    `  name: ${scalar(name)}`,
    'subjects:',
    '  - apiGroup: rbac.authorization.k8s.io',
    '    kind: Group',
    `    name: ${scalar(team)}`,
  )
  return lines.join('\n') + '\n'
}

/** teamGroupName is the name a cluster is told for a group. */
export function teamGroupName(k8sName: string): string {
  return `kubemg:g:${k8sName}`
}

/** buildTeamRole is the whole helper: validate, warn, and write the manifests. */
export function buildTeamRole(input: TeamRoleInput): TeamRoleResult {
  const errors = validate(input)
  const warnings = warningsFor(input)
  if (errors.length > 0) return { errors, warnings, manifests: [], yaml: '' }

  const team = teamGroupName(input.k8sName)
  const manifests: TeamRoleManifest[] = []
  if (input.namespaces.length === 0) {
    manifests.push(
      { kind: 'ClusterRole', name: input.roleName, yaml: roleYaml('ClusterRole', input.roleName, undefined, input.rules) },
      {
        kind: 'ClusterRoleBinding',
        name: input.roleName,
        yaml: bindingYaml('ClusterRoleBinding', 'ClusterRole', input.roleName, undefined, team),
      },
    )
  } else {
    for (const namespace of [...new Set(input.namespaces)]) {
      manifests.push(
        { kind: 'Role', name: input.roleName, namespace, yaml: roleYaml('Role', input.roleName, namespace, input.rules) },
        {
          kind: 'RoleBinding',
          name: input.roleName,
          namespace,
          yaml: bindingYaml('RoleBinding', 'Role', input.roleName, namespace, team),
        },
      )
    }
  }
  return { errors, warnings, manifests, yaml: manifests.map((m) => m.yaml).join('---\n') }
}

/** applyCommand is the line an operator pastes to apply the YAML by hand. */
export function applyCommand(): string {
  return 'kubectl apply -f team-role.yaml'
}

/** The part of a binding the status check reads; the console's list entry has it. */
export interface BindingFact {
  name: string
  /** Empty for a ClusterRoleBinding. */
  namespace?: string
  role_kind: string
  role_name: string
  cluster_scoped?: boolean
  subjects: { kind: string; name: string }[]
}

export type TeamBindingState = 'bound' | 'not-bound' | 'different'

export interface TeamBindingStatus {
  /** The namespace, or empty for the cluster-wide check. */
  namespace: string
  state: TeamBindingState
  /** For `different`: what the team is bound to there instead. */
  others: string[]
}

/** The roles a team is bound to where it is not the one that was generated. */
function describeBinding(binding: BindingFact): string {
  return `${binding.role_kind} ${binding.role_name}`
}

/**
 * teamBindingStatus says, for each place the generated role should apply, whether
 * the cluster's bindings agree: the team is bound to that role (`bound`), to
 * nothing (`not-bound`), or only to some other role (`different`). It reads what
 * the cluster reports and keeps nothing: the answer is only as old as the read.
 */
export function teamBindingStatus(
  input: Pick<TeamRoleInput, 'k8sName' | 'roleName' | 'namespaces'>,
  bindings: BindingFact[],
): TeamBindingStatus[] {
  const team = teamGroupName(input.k8sName)
  const forTeam = bindings.filter((b) => b.subjects.some((s) => s.kind === 'Group' && s.name === team))

  const check = (namespace: string, there: BindingFact[], wantKind: 'Role' | 'ClusterRole'): TeamBindingStatus => {
    if (there.some((b) => b.role_kind === wantKind && b.role_name === input.roleName)) {
      return { namespace, state: 'bound', others: [] }
    }
    if (there.length > 0) {
      return { namespace, state: 'different', others: [...new Set(there.map(describeBinding))] }
    }
    return { namespace, state: 'not-bound', others: [] }
  }

  if (input.namespaces.length === 0) {
    return [check('', forTeam.filter((b) => !b.namespace), 'ClusterRole')]
  }
  return [...new Set(input.namespaces)].map((namespace) =>
    check(
      namespace,
      forTeam.filter((b) => b.namespace === namespace),
      'Role',
    ),
  )
}
