package v1alpha1

import (
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterCredentialsParameters identifies the cluster and datacenter to observe.
type ClusterCredentialsParameters struct {
	// ClusterID is the ScyllaDB Cloud cluster ID.
	// +kubebuilder:validation:Minimum=1
	ClusterID int64 `json:"clusterId"`
	// Datacenter selects a datacenter by name. It can be omitted for a single datacenter cluster.
	// +optional
	Datacenter string `json:"datacenter,omitempty"`
}

// ClusterCredentialsObservation contains CQL connection information without the password.
type ClusterCredentialsObservation struct {
	// Username is the CQL username.
	Username string `json:"username,omitempty"`
	// Seeds contains comma-separated node DNS names without ports.
	Seeds string `json:"seeds,omitempty"`
	// Datacenter is the selected datacenter name.
	Datacenter string `json:"datacenter,omitempty"`
	// ClusterName is the ScyllaDB Cloud cluster name.
	ClusterName string `json:"clusterName,omitempty"`
}

// ClusterCredentialsSpec defines the cluster whose CQL credentials are published.
type ClusterCredentialsSpec struct {
	xpv2.ClusterManagedResourceSpec `json:",inline"`
	ForProvider                     ClusterCredentialsParameters `json:"forProvider"`
}

// ClusterCredentialsStatus contains the observed connection information.
type ClusterCredentialsStatus struct {
	xpv2.ManagedResourceStatus `json:",inline"`
	AtProvider                 ClusterCredentialsObservation `json:"atProvider,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:storageversion

// ClusterCredentials publishes CQL credentials for an existing cluster without changing it.
// +kubebuilder:printcolumn:name="SYNCED",type="string",JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="READY",type="string",JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="AGE",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:resource:scope=Cluster,categories={crossplane,managed,scylladbcloud}
type ClusterCredentials struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ClusterCredentialsSpec   `json:"spec"`
	Status            ClusterCredentialsStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ClusterCredentialsList contains ClusterCredentials resources.
type ClusterCredentialsList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterCredentials `json:"items"`
}

// ClusterCredentialsGroupVersionKind identifies the ClusterCredentials API.
var ClusterCredentialsGroupVersionKind = CRDGroupVersion.WithKind("ClusterCredentials")

func init() {
	SchemeBuilder.Register(&ClusterCredentials{}, &ClusterCredentialsList{})
}
