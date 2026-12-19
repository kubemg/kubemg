import { describe, expect, it } from 'vitest'
import {
  buildTeamRole,
  templateRules,
  teamGroupName,
  teamBindingStatus,
  warningsFor,
  type BindingFact,
  type TeamRoleInput,
  type TeamRoleTemplate,
} from './teamRole'
import shellGolden from './teamRole.golden/shell.yaml?raw'
import logsGolden from './teamRole.golden/logs.yaml?raw'
import restartGolden from './teamRole.golden/restart.yaml?raw'
import blankGolden from './teamRole.golden/blank-cluster.yaml?raw'

function input(template: TeamRoleTemplate, names: string[], roleName: string, namespaces = ['payments']): TeamRoleInput {
  return { k8sName: 'sdl', roleName, namespaces, rules: templateRules(template, names) }
}

describe('team role YAML', () => {
  // Each template's output is a file in teamRole.golden: a change to the text an
  // operator applies shows up in review as a change to that file.
  it('shell into named workloads matches its golden file', () => {
    expect(buildTeamRole(input('shell', ['sdl-api-0'], 'sdl-shell')).yaml).toBe(shellGolden)
  })

  it('read logs only matches its golden file', () => {
    expect(buildTeamRole(input('logs', [], 'sdl-logs')).yaml).toBe(logsGolden)
  })

  it('restart named deployments matches its golden file', () => {
    expect(buildTeamRole(input('restart', ['sdl-api'], 'sdl-restart')).yaml).toBe(restartGolden)
  })

  it('a blank role with no namespace is a ClusterRole and a ClusterRoleBinding', () => {
    expect(buildTeamRole(input('blank', [], 'sdl-custom', [])).yaml).toBe(blankGolden)
  })

  it('binds to the team name a cluster is told, and to nothing else', () => {
    expect(teamGroupName('sdl')).toBe('kubemg:g:sdl')
    const result = buildTeamRole(input('logs', [], 'sdl-logs', ['a', 'b']))
    expect(result.manifests.map((m) => `${m.kind}/${m.namespace}`)).toEqual([
      'Role/a',
      'RoleBinding/a',
      'Role/b',
      'RoleBinding/b',
    ])
    expect(result.yaml.match(/name: kubemg:g:sdl/g)).toHaveLength(2)
    expect(result.yaml).not.toMatch(/kubemg:(view|edit|cluster-admin|users)/)
  })
})

describe('team role warnings', () => {
  const codes = (rules: TeamRoleInput['rules'], namespaces = ['payments']) =>
    warningsFor({ namespaces, rules }).map((w) => w.code)

  it('says nothing about a clean role', () => {
    expect(codes(templateRules('logs'))).toEqual([])
    expect(codes(templateRules('restart', ['sdl-api']))).toEqual([])
  })

  it('warns about a wildcard in any field', () => {
    for (const field of ['apiGroups', 'resources', 'verbs'] as const) {
      const rule = { apiGroups: ['apps'], resources: ['pods'], verbs: ['get'], resourceNames: [] }
      rule[field] = ['*']
      expect(codes([rule])).toContain('wildcard')
    }
  })

  it('warns about secrets, including through a wildcard', () => {
    const rule = { apiGroups: [''], resources: ['secrets'], verbs: ['get'], resourceNames: [] }
    expect(codes([rule])).toContain('secrets')
    expect(codes([{ ...rule, resources: ['*'] }])).toContain('secrets')
  })

  it('warns about escalate, bind and impersonate', () => {
    for (const verb of ['escalate', 'bind', 'impersonate']) {
      const rule = { apiGroups: ['rbac.authorization.k8s.io'], resources: ['roles'], verbs: [verb], resourceNames: [] }
      expect(codes([rule])).toContain('privilege')
    }
  })

  it('warns about pods/exec without names, and not with them', () => {
    expect(codes(templateRules('shell'))).toContain('exec-any-pod')
    const named = codes(templateRules('shell', ['sdl-api-0']))
    expect(named).not.toContain('exec-any-pod')
    // Naming a pod brings the other note: Deployment pods are renamed on restart.
    expect(named).toContain('random-pod-names')
  })

  it('warns that no namespace means cluster-wide, and that a blank role does nothing', () => {
    expect(codes(templateRules('logs'), [])).toContain('cluster-wide')
    expect(codes([])).toEqual(['no-rules'])
  })
})

describe('team role input checks', () => {
  it('refuses a group with no Kubernetes name and writes nothing', () => {
    const result = buildTeamRole({ ...input('logs', [], 'x'), k8sName: '' })
    expect(result.errors.join(' ')).toMatch(/no Kubernetes name/)
    expect(result.yaml).toBe('')
  })

  it('refuses a bad role name, a bad namespace and an incomplete rule', () => {
    const result = buildTeamRole({
      k8sName: 'sdl',
      roleName: 'Not Valid',
      namespaces: ['ok', 'Bad_NS'],
      rules: [{ apiGroups: [], resources: [], verbs: [], resourceNames: [] }],
    })
    expect(result.errors).toHaveLength(5)
    expect(result.manifests).toEqual([])
  })

  it('quotes anything that is not a plain token', () => {
    const rules = [{ apiGroups: [''], resources: ['pods'], verbs: ['get'], resourceNames: ['a: b', '*'] }]
    const result = buildTeamRole({ k8sName: 'sdl', roleName: 'r', namespaces: ['n'], rules })
    expect(result.yaml).toContain('resourceNames: ["a: b", "*"]')
  })
})

describe('team binding status', () => {
  const team = { k8sName: 'sdl', roleName: 'sdl-shell', namespaces: ['payments', 'orders'] }
  const binding = (over: Partial<BindingFact>): BindingFact => ({
    name: 'sdl-shell',
    namespace: 'payments',
    role_kind: 'Role',
    role_name: 'sdl-shell',
    subjects: [{ kind: 'Group', name: 'kubemg:g:sdl' }],
    ...over,
  })

  it('says bound, not bound and different, per namespace', () => {
    const status = teamBindingStatus(team, [
      binding({}),
      binding({ namespace: 'orders', name: 'other', role_name: 'edit-everything', role_kind: 'ClusterRole' }),
    ])
    expect(status).toEqual([
      { namespace: 'payments', state: 'bound', others: [] },
      { namespace: 'orders', state: 'different', others: ['ClusterRole edit-everything'] },
    ])
    expect(teamBindingStatus(team, [])).toEqual([
      { namespace: 'payments', state: 'not-bound', others: [] },
      { namespace: 'orders', state: 'not-bound', others: [] },
    ])
  })

  it('ignores a binding of someone else, and a binding of the same name for another team', () => {
    const status = teamBindingStatus(team, [
      binding({ subjects: [{ kind: 'Group', name: 'kubemg:g:uec' }] }),
      binding({ subjects: [{ kind: 'User', name: 'kubemg:g:sdl' }] }),
    ])
    expect(status.map((s) => s.state)).toEqual(['not-bound', 'not-bound'])
  })

  it('does not count a binding to a role of the right name but the wrong kind as bound', () => {
    const status = teamBindingStatus({ ...team, namespaces: ['payments'] }, [binding({ role_kind: 'ClusterRole' })])
    expect(status[0].state).toBe('different')
  })

  it('checks a ClusterRoleBinding when no namespace was chosen', () => {
    const cluster = { ...team, namespaces: [] }
    const crb = binding({ namespace: undefined, role_kind: 'ClusterRole', cluster_scoped: true })
    expect(teamBindingStatus(cluster, [crb])).toEqual([{ namespace: '', state: 'bound', others: [] }])
    // A namespaced binding is not the cluster-wide one.
    expect(teamBindingStatus(cluster, [binding({})])[0].state).toBe('not-bound')
  })
})
