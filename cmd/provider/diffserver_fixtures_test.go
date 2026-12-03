package main

const (
	clusterProviderConfig = `
apiVersion: scylladbcloud.m.crossplane.io/v1beta1
kind: ClusterProviderConfig
metadata:
  name: default
spec:
  credentials:
    source: Secret
    secretRef:
      name: provider-secret
      namespace: crossplane-system
      key: credentials
`
	legacyProviderConfig = `
apiVersion: scylladbcloud.crossplane.io/v1beta1
kind: ProviderConfig
metadata:
  name: default
spec:
  credentials:
    source: Secret
    secretRef:
      name: provider-secret
      namespace: crossplane-system
      key: credentials
`
	namespacedCluster = `
apiVersion: scylladbcloud.scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: example
  namespace: team-a
spec:
  forProvider:
    name: example
    cloud: AWS
    region: us-east-1
    nodeType: i3.xlarge
    minNodes: 3
  providerConfigRef:
    kind: ClusterProviderConfig
    name: default
`
	namespacedClusterActual = `
apiVersion: scylladbcloud.scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: example
  namespace: team-a
  annotations:
    crossplane.io/external-name: "1234"
spec:
  forProvider:
    name: example
    cloud: AWS
    region: us-east-1
    nodeType: i3.xlarge
    minNodes: 3
  providerConfigRef:
    kind: ClusterProviderConfig
    name: default
status:
  atProvider:
    id: "1234"
    clusterId: 1234
    name: example
    cloud: AWS
    region: us-east-1
    nodeType: i3.xlarge
    minNodes: 3
    backupRetentionDays: 1
    alternatorWriteIsolation: only_rmw_uses_lwt
    enableDns: true
    enableVpcPeering: true
    userApiInterface: CQL
    cidrBlock: 172.31.0.0/16
    scyllaVersion: "2025.1.0"
    nodeDiskSize: 950
    availabilityZoneIds: [use1-az1, use1-az4, use1-az5]
    encryptionAtRest:
      - enabled: true
        keyId: key-1234
        provider: AWS
`
	namespacedClusterScaledOut = `
apiVersion: scylladbcloud.scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: example
  namespace: team-a
spec:
  forProvider:
    name: example
    cloud: AWS
    region: us-east-1
    nodeType: i3.xlarge
    minNodes: 6
  providerConfigRef:
    kind: ClusterProviderConfig
    name: default
`
	namespacedClusterMoved = `
apiVersion: scylladbcloud.scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: example
  namespace: team-a
spec:
  forProvider:
    name: example
    cloud: AWS
    region: us-west-2
    nodeType: i3.xlarge
    minNodes: 3
  providerConfigRef:
    kind: ClusterProviderConfig
    name: default
`
	clusterAllowListRuleActual = `
apiVersion: scylladbcloud.scylladbcloud.crossplane.io/v1alpha1
kind: AllowListRule
metadata:
  name: example
  annotations:
    crossplane.io/external-name: "456"
spec:
  forProvider:
    clusterId: 1234
    cidrBlock: 203.0.113.10/32
  providerConfigRef:
    name: default
status:
  atProvider:
    id: "456"
    ruleId: 456
    clusterId: 1234
    cidrBlock: 203.0.113.10/32
`
	clusterAllowListRuleOtherCluster = `
apiVersion: scylladbcloud.scylladbcloud.crossplane.io/v1alpha1
kind: AllowListRule
metadata:
  name: example
spec:
  forProvider:
    clusterId: 5678
    cidrBlock: 203.0.113.10/32
  providerConfigRef:
    name: default
`
	clusterAllowListRuleOtherCIDR = `
apiVersion: scylladbcloud.scylladbcloud.crossplane.io/v1alpha1
kind: AllowListRule
metadata:
  name: example
spec:
  forProvider:
    clusterId: 1234
    cidrBlock: 203.0.113.20/32
  providerConfigRef:
    name: default
`
	missingProviderConfigCluster = `
apiVersion: scylladbcloud.scylladbcloud.m.crossplane.io/v1alpha1
kind: Cluster
metadata:
  name: example
  namespace: team-a
spec:
  forProvider:
    name: example
    region: us-east-1
  providerConfigRef:
    kind: ProviderConfig
    name: missing
`
)
