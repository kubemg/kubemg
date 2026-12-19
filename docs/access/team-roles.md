# Team roles

A team can be given *less* than `view`: for example, a shell in three named pods and nothing else. The `custom` grant level does this. Kubernetes RBAC only adds, so a team that holds `view` always has all of `view` in its namespaces. A `custom` grant asserts no role group at all, and what the team may do is decided only by the Roles your cluster binds to the team.

This page walks through one team from start to finish. It needs an [agent-mode](../clusters/agent.md) cluster, and the group must be a [team group](model.md#team-groups): it needs a Kubernetes name.

## How it works

On a call under a `custom` grant, KubeMG asserts the person (`kubemg:u:<username>`), `kubemg:users`, and the team (`kubemg:g:<kubernetes-name>`), and **none** of `kubemg:view`, `kubemg:edit` or `kubemg:cluster-admin`. The cluster then decides, through the Roles bound to `kubemg:g:<kubernetes-name>`. KubeMG keeps no copy of what that allows. Removing someone from the group removes their access, with no change on the cluster.

`custom` is refused, with the reason, in these places:

- on a **direct user grant**, because a user has no team name for a Role to be bound to;
- on an **SSO rule's own Kubernetes role**, for the same reason (see below for the way to do it);
- on a **direct-mode cluster**, which has no agent to assert a team;
- for a **group with no Kubernetes name**.

KubeMG's own features treat `custom` as the least privilege: Secrets are hidden in the GitOps views, a posture finding cannot be acknowledged, and an alert cannot be muted. Namespace scope, guardrails, [just-in-time access](jit.md) and the audit trail work as for any other level. When grants are merged, `custom` ranks below `view`, so it never lowers someone who also holds `view` through another group.

`kubemg:users` is asserted on every call, and the manifests KubeMG installs bind a few read-only rules to it: reading CRD definitions, Gateway API and Istio objects, and PrometheusRules. A `custom` member can read those too.

## Steps

1. **Create the group** and give it a Kubernetes name, for example `sdl` ([Users and groups](users-and-groups.md)).
2. **Grant it `custom`** on the cluster, on the [permissions page](model.md), with the namespaces it works in. Namespace scope is enforced by KubeMG as usual.
3. **Re-apply the cluster's agent package and confirm the team** on the Agent install sheet, once per group on that cluster ([Team groups](model.md#team-groups)). Until then the team is not asserted, and the members carry `kubemg:users` alone.
4. **Bind a Role to the team in the cluster, once.** For a shell into one named pod:

    ```yaml
    apiVersion: rbac.authorization.k8s.io/v1
    kind: Role
    metadata:
      name: sdl-shell
      namespace: payments
    rules:
      - apiGroups: [""]
        resources: ["pods"]
        verbs: ["get"]
        resourceNames: ["sdl-api-0"]
      - apiGroups: [""]
        resources: ["pods/exec"]
        verbs: ["create"]
        resourceNames: ["sdl-api-0"]
    ---
    apiVersion: rbac.authorization.k8s.io/v1
    kind: RoleBinding
    metadata:
      name: sdl-shell
      namespace: payments
    roleRef:
      apiGroup: rbac.authorization.k8s.io
      kind: Role
      name: sdl-shell
    subjects:
      - apiGroup: rbac.authorization.k8s.io
        kind: Group
        name: kubemg:g:sdl
    ```

5. **Add people** by adding them to the group. With single sign-on, add an SSO rule that maps the identity provider's group to this **local group** (the rule's *Local group* field), so signing in puts the person in the team. Do not use the rule's own Kubernetes role for this.

Use a RoleBinding, not a ClusterRoleBinding, so the team's reach stays inside the namespaces of its grant.

## Things to know

- Pods made by a Deployment or StatefulSet get new names when they restart, and a rule that names a pod stops matching. For "shell into app X", give the app its own namespace, or use pods with stable names.
- `pods/exec` without `resourceNames` opens a shell in every pod the Role covers. `secrets`, wildcards, and the verbs `escalate`, `bind` and `impersonate` deserve a second look before they are bound to a team.
- KubeMG never writes this RBAC itself. You apply it, or the person applying it does, with their own rights.
