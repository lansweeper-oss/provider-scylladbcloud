package clustercredentials

import (
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/ratelimiter"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"github.com/crossplane/upjet/v2/pkg/controller"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/lansweeper-oss/provider-scylladbcloud/internal/features"
)

// Setup registers a managed reconciler for a ClusterCredentials scope.
func Setup(mgr ctrl.Manager, o controller.Options, gvk schema.GroupVersionKind, mg resource.Managed) error {
	name := managed.ControllerName(gvk.String())
	opts := []managed.ReconcilerOption{
		managed.WithExternalConnector(&Connector{Client: mgr.GetClient(), Setup: o.SetupFn}),
		managed.WithLogger(o.Logger.WithValues("controller", name)),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorderFor(name))), //nolint:staticcheck
		managed.WithPollInterval(o.PollInterval),
		managed.WithTimeout(3 * time.Minute),
	}
	if o.PollJitter != 0 {
		opts = append(opts, managed.WithPollJitterHook(o.PollJitter))
	}
	if o.Features.Enabled(features.EnableBetaManagementPolicies) {
		opts = append(opts, managed.WithManagementPolicies())
	}
	if o.MetricOptions != nil {
		opts = append(opts, managed.WithMetricRecorder(o.MetricOptions.MRMetrics))
	}
	r := managed.NewReconciler(mgr, resource.ManagedKind(gvk), opts...)
	return ctrl.NewControllerManagedBy(mgr).
		Named(name).
		WithOptions(o.ForControllerRuntime()).
		WithEventFilter(resource.DesiredStateChanged()).
		For(mg).
		Complete(ratelimiter.NewReconciler(name, r, o.GlobalRateLimiter))
}
