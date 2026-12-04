# Provider ScyllaDB Cloud

`provider-scylladbcloud` is a [Crossplane](https://crossplane.io/) provider that
manages [ScyllaDB Cloud](https://cloud.docs.scylladb.com/) resources from
Kubernetes. Built with [Upjet](https://github.com/crossplane/upjet) code
generation tools, it runs the upstream Terraform provider in-process and exposes
XRM-conformant managed resources for clusters, serverless clusters, cluster
connections, allowlist rules and VPC peerings.

[![Upstream Terraform Provider](https://img.shields.io/badge/upstream_terraform_provider-v1.14.0-blue?logo=terraform)](https://github.com/scylladb/terraform-provider-scylladbcloud/tree/v1.14.0)

## Getting Started

### Prerequisites

- A Kubernetes cluster with [Crossplane](https://crossplane.io/) installed
- A ScyllaDB Cloud account and an API token

### Authentication

Create a Kubernetes secret containing your ScyllaDB Cloud credentials as JSON.
`token` is required; `endpoint` is optional and defaults to
`https://api.cloud.scylladb.com`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: scylladbcloud-creds
  namespace: crossplane-system
type: Opaque
stringData:
  credentials: |
    {
      "token": "your-api-token",
      "endpoint": "https://api.cloud.scylladb.com"
    }
```

Then reference it in a `ProviderConfig`:

```yaml
apiVersion: scylladbcloud.crossplane.io/v1beta1
kind: ProviderConfig
metadata:
  name: default
spec:
  credentials:
    source: Secret
    secretRef:
      name: scylladbcloud-creds
      namespace: crossplane-system
      key: credentials
```

### Managed resources

All resources are in the `scylladbcloud.crossplane.io` group
(cluster-scoped) and `scylladbcloud.m.crossplane.io`
(namespaced):

| Kind | Terraform resource |
|------|--------------------|
| `Cluster` | `scylladbcloud_cluster` |
| `ServerlessCluster` | `scylladbcloud_serverless_cluster` |
| `ClusterConnection` | `scylladbcloud_cluster_connection` |
| `AllowListRule` | `scylladbcloud_allowlist_rule` |
| `VpcPeering` | `scylladbcloud_vpc_peering` |

### Importing a cluster

To manage or observe a cluster that already exists, set the `crossplane.io/external-name` annotation
of a `Cluster` or a `ServerlessCluster` to either the numeric cluster ID or the cluster name:

```yaml
apiVersion: scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: prod
  annotations:
    crossplane.io/external-name: prod-cluster   # or its ID, e.g. "12345"
spec:
  managementPolicies: ["Observe"]
  forProvider:
    name: prod-cluster
    region: us-east-1
```

The provider looks the name up among the account's clusters, skipping deleted ones,
and replaces it with the cluster ID on the first reconcile.
A name that several clusters share is an error, dedicated and serverless clusters alike,
so use the ID for those.
Use the ID as well for a cluster whose name is a number, since a number is always read as an ID.

### Cluster connection secret

Set `spec.writeConnectionSecretToRef` on a `Cluster` to get its CQL credentials
in a Kubernetes secret, the same data the `scylladbcloud_cql_auth` Terraform data source returns.
Upjet has no data source support, so the provider adds the credentials to the cluster resource and
fetches them from the API once the cluster exists.
The secret has these keys:

| Key | Value |
|-----|-------|
| `username` | Username of the cluster's default CQL user |
| `password` | Password of that user |
| `seeds` | Comma-separated node DNS names |
| `ca.crt` | CA certificate for TLS connections, if in-transit encryption is enabled |
| `datacenter` | Datacenter name, e.g. `AWS_US_EAST_1` |
| `clusterName` | Cluster name |
| `connectionString` | `cassandra://user:password@host:9042,...`, with the user and password percent-encoded |

The username is also exposed in `status.atProvider.cqlUsername`.
With VPC peering enabled (`enableVpcPeering`, the default), the node DNS names resolve to private IPs,
so `seeds` and `connectionString` only work from a peered network.

#### BYOP (bring your own password) and credentials rotation

The secret starts with the password ScyllaDB Cloud generated for the default `scylla` user
when the cluster was created. The provider fetches it once, so it doesn't cost an API call on every reconcile.

The ScyllaDB Cloud API can't change that password: the only way is `ALTER ROLE` over CQL,
and the API's connect endpoint keeps returning the generated password afterwards.
So, to use a password of your own instead, or to rotate it, let the provider run the `ALTER ROLE`:
put the password in a secret of your own and point `passwordSecretRef` at it.

```yaml
apiVersion: scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: prod
spec:
  forProvider:
    # ...
    passwordSecretRef:
      name: prod-cql-password
      key: password
  writeConnectionSecretToRef:
    name: prod-cql
```

A cluster-scoped `Cluster` (`scylladbcloud.crossplane.io`) also needs `namespace` in `passwordSecretRef`.

When that password differs from the one in the connection secret, the provider logs in with the current
password, changes it, and then updates `password` and `connectionString` in the connection secret.
On a new cluster this happens on the first update after the create, since the API can't take a password
at creation. While a desired password is set, the connection secret never holds the generated one:
on a new cluster, `password` and `connectionString` only show up once your password is in place.
To rotate again, change the value in your secret.
Crossplane doesn't watch referenced secrets, so the provider picks the change up on its next poll
(`--poll`, 10 minutes by default). To apply it right away, change any annotation of the `Cluster`, e.g.
`kubectl annotate --overwrite -n <namespace> clusters.scylladbcloud.m.crossplane.io/prod rotated-at="$(date +%s)"`.
Keep `passwordSecretRef` set once you've used it. Removing it leaves the password as it is, but after a provider
restart the connection secret goes back to the generated password, which no longer works.

Things to know:

- The provider must reach the cluster's CQL port (9042) from where it runs.
  For a public cluster (`enableVpcPeering: false`), add the provider's egress IP with an `AllowListRule`.
  For a cluster with VPC peering, the default, the provider has to run in a network peered with it.
  Clusters that only accept TLS connections aren't supported yet.
- Until the change works, the cluster doesn't sync and other updates to it wait.
- Don't change the password with `ALTER ROLE` yourself while `passwordSecretRef` is set.
  If the provider can log in with neither the desired password nor the last one it knew,
  it can't change it: run `ALTER ROLE` to set the desired password and the provider picks it up.
- The provider keeps the current password in memory only. After a restart,
  it logs in once per cluster to check whether the desired password works.
- The connection secret also gets an `attribute.password` key, a copy of your desired password.
  Upjet writes every sensitive attribute of the resource there and has no way to leave one out;
  the provider needs the attribute to read your secret.
  Use `password`, which is the one that works: the two only differ while a change is pending or failing.

### Simulating changes

The provider image also serves upjet's diff gRPC service (`provider internal
diff-server`, declared as the `DiffServer` package capability), which the
Crossplane CLI's simulate commands use to show what applying a manifest would
change (create, update, replace or no-op). Plans are computed offline: the
server never reads credentials, never contacts a cluster and refuses every
request to the ScyllaDB Cloud API.

### Client cache

Configuring a ScyllaDB Cloud client preloads deployment metadata (Scylla
versions, cloud providers and regions) from the API. The provider keeps one
client per set of credentials and rebuilds it after `--client-cache-ttl`
(`CLIENT_CACHE_TTL`, default `30m`).

## Developing

Run code-generation pipeline:

```console
make generate
```

Run against a Kubernetes cluster (out of cluster):

```console
make run
```

or (deploying in-cluster):

```console
make local-deploy
```

Run e2e tests (locally in a KinD cluster, against a real ScyllaDB Cloud
account; see [e2e/README.md](e2e/README.md) for cost and the opt-in suites):

```console
export SCYLLADB_CLOUD_TOKEN=<your API token>
make e2e
```

Build, push, and install:

```console
make all
```

Build binary:

```console
make build
```

## Contributing

Refer to Crossplane's [CONTRIBUTING.md] file for more information on how the
Crossplane community prefers to work. The [Provider Development][provider-dev]
guide may also be of use.

## Report a Bug

For filing bugs, suggesting improvements, or requesting new features, please
open an [issue].

## Code of conduct

This project follows the [CNCF Code of Conduct](https://github.com/cncf/foundation/blob/master/code-of-conduct.md).

It also adheres to the [Crossplane AI Policy](https://github.com/crossplane/crossplane/blob/main/AI_POLICY.md).

## Licensing

`provider-scylladbcloud` is under the Apache 2.0 [license](LICENSE).

<!-- Links -->

[CONTRIBUTING.md]: https://github.com/crossplane/crossplane/blob/main/contributing
[issue]: https://github.com/lansweeper-oss/provider-scylladbcloud/issues
[provider-dev]: https://github.com/crossplane/crossplane/blob/master/contributing/guide-provider-development.md
