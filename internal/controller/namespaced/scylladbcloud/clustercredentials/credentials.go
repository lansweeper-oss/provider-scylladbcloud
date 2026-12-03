// Package clustercredentials registers the namespaced ClusterCredentials controller.
package clustercredentials

import (
	"github.com/crossplane/upjet/v2/pkg/controller"
	ctrl "sigs.k8s.io/controller-runtime"

	v1alpha1 "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced/scylladbcloud/v1alpha1"
	credentials "github.com/lansweeper-oss/provider-scylladbcloud/internal/controller/clustercredentials"
)

// Setup adds the ClusterCredentials reconciler to the manager.
func Setup(mgr ctrl.Manager, o controller.Options) error {
	return credentials.Setup(mgr, o, v1alpha1.ClusterCredentialsGroupVersionKind, &v1alpha1.ClusterCredentials{})
}

// SetupGated starts the reconciler when its CRD becomes established.
func SetupGated(mgr ctrl.Manager, o controller.Options) error {
	o.Gate.Register(func() {
		if err := Setup(mgr, o); err != nil {
			mgr.GetLogger().Error(err, "cannot set up ClusterCredentials reconciler")
		}
	}, v1alpha1.ClusterCredentialsGroupVersionKind)
	return nil
}

// SetupWebhookWithManager registers the ClusterCredentials webhook.
func SetupWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &v1alpha1.ClusterCredentials{}).Complete()
}
