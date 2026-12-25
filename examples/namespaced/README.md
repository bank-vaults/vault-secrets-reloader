# VaultReloader v1alpha1

This experimental API defines a namespace's reload policy. The current controller
runs in annotation mode and does not reconcile these resources. Helm does not
install this CRD. Applying an example has no effect on running workloads.

## Workload selection

Use one [VaultReloader named default](minimal.yaml) per namespace. A missing
`spec` and `spec: {}` have the same defaults. Omitting `destinations` is
equivalent to the following selection.

```yaml
spec:
  destinations:
    - kind: ALL
```

`ALL` covers Deployments, StatefulSets and DaemonSets in the resource's namespace.
Use it alone or list the desired kinds once each. An empty list is invalid.
An optional label selector matches labels on the workload object.
A selector on `ALL` applies to all three kinds.

Each selected workload must also opt in on the workload or its Pod template.

```yaml
metadata:
  annotations:
    secrets-reloader.security.bank-vaults.io/reload-on-secret-change: "true"
```

See the [filtered example](advanced.yaml) for a per-kind selector. The Vault
connection and paths come from the workload. The API has no field for selecting
a different namespace or ServiceAccount.

## Policy defaults

| Field under spec | Default | Meaning |
| --- | --- | --- |
| `suspend` | `false` | [Pause](suspended.yaml) polling and new rollouts for this namespace while keeping recorded revisions. |
| `source.type` | `VaultKVv2` | Watch unpinned KV v2 references. |
| `source.pollInterval` | Inherited | Use the operator interval (initially one minute) unless a positive duration is supplied. |
| `strategy.match.type` | `WorkloadReferences` | Match changes to paths referenced by a workload. |
| `strategy.update.type` | `PatchPodTemplate` | Write a revision annotation to the Pod template. |
| `strategy.wait.type` | `Parallel` | Allow concurrent rollouts. |
| `strategy.wait.maxConcurrentRollouts` | 5 for Parallel, 1 for Sequential | Limit the number of rollouts waiting for completion in this namespace. |
| `strategy.wait.timeout` | `10m` | Limit the wait for each rollout. |

The API server leaves an omitted `spec` or `destinations` field absent so
server-side apply can later set it without claiming ownership of defaults.
Use `spec.WithDefaults()` to resolve the effective policy in Go.

The rollout limit is resolved from the wait type, so an omitted limit stays
absent from the stored spec. For sequential rollouts omit it or set it to 1.

```yaml
spec:
  strategy:
    wait:
      type: Sequential
```

To resume, set `suspend` to `false` on the same resource. A pause does not
cancel a rollout that Kubernetes has already started.

The status subresource records conditions, counts and per-workload progress.
Each target tracks the workload UID, metadata versions keyed by path digest,
and the desired, requested and observed revisions. Keep secret values,
credentials and raw Vault paths out of status.

## Development

Edit the [Go types](../../api/v1alpha1/vaultreloader_types.go) and regenerate
the [CRD](../../config/crd/bases/secrets-reloader.security.bank-vaults.io_vaultreloaders.yaml)
and DeepCopy methods from the repository root.

```sh
make generate-api manifests
make test-api
```

The tests run an isolated Kubernetes API server and etcd using envtest.
They do not require a kubeconfig or Vault.
