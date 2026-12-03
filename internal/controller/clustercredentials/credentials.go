// Package clustercredentials observes CQL credentials without changing ScyllaDB Cloud resources.
package clustercredentials

import (
	"context"
	"fmt"

	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/crossplane/upjet/v2/pkg/terraform"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cluster "github.com/lansweeper-oss/provider-scylladbcloud/apis/cluster/scylladbcloud/v1alpha1"
	namespaced "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced/scylladbcloud/v1alpha1"
)

// Connector resolves the same provider configuration and client as the generated controllers.
type Connector struct {
	Client client.Client
	Setup  terraform.SetupFn
}

// Connect builds an observer without contacting ScyllaDB Cloud during deletion.
func (c *Connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	if !mg.GetDeletionTimestamp().IsZero() {
		return &external{}, nil
	}
	setup, err := c.Setup(ctx, c.Client, mg)
	if err != nil {
		return nil, err
	}
	return &external{meta: setup.Meta}, nil
}

type external struct {
	meta any
}

func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	if !mg.GetDeletionTimestamp().IsZero() {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}
	clusterID, datacenter, err := parameters(mg)
	if err != nil {
		return managed.ExternalObservation{}, err
	}
	credentials, err := provider.ReadClusterCQLCredentials(ctx, e.meta, clusterID, datacenter)
	if err != nil {
		mg.SetConditions(xpv2.Unavailable())
		return managed.ExternalObservation{}, err
	}
	setObservation(mg, credentials)
	mg.SetConditions(xpv2.Available())
	return managed.ExternalObservation{
		ResourceExists:   true,
		ResourceUpToDate: true,
		ConnectionDetails: managed.ConnectionDetails{
			"username":    []byte(credentials.Username),
			"password":    []byte(credentials.Password),
			"seeds":       []byte(credentials.Seeds),
			"datacenter":  []byte(credentials.Datacenter),
			"clusterName": []byte(credentials.ClusterName),
		},
	}, nil
}

func parameters(mg resource.Managed) (int64, string, error) {
	switch cr := mg.(type) {
	case *namespaced.ClusterCredentials:
		return cr.Spec.ForProvider.ClusterID, cr.Spec.ForProvider.Datacenter, nil
	case *cluster.ClusterCredentials:
		return cr.Spec.ForProvider.ClusterID, cr.Spec.ForProvider.Datacenter, nil
	default:
		return 0, "", fmt.Errorf("managed resource is not ClusterCredentials")
	}
}

func setObservation(mg resource.Managed, c provider.ClusterCQLCredentials) {
	switch cr := mg.(type) {
	case *namespaced.ClusterCredentials:
		cr.Status.AtProvider = namespaced.ClusterCredentialsObservation{
			Username: c.Username, Seeds: c.Seeds, Datacenter: c.Datacenter, ClusterName: c.ClusterName,
		}
	case *cluster.ClusterCredentials:
		cr.Status.AtProvider = cluster.ClusterCredentialsObservation{
			Username: c.Username, Seeds: c.Seeds, Datacenter: c.Datacenter, ClusterName: c.ClusterName,
		}
	}
}

func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	observation, err := e.Observe(ctx, mg)
	return managed.ExternalCreation{ConnectionDetails: observation.ConnectionDetails}, err
}

func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	observation, err := e.Observe(ctx, mg)
	return managed.ExternalUpdate{ConnectionDetails: observation.ConnectionDetails}, err
}

func (e *external) Delete(context.Context, resource.Managed) (managed.ExternalDelete, error) {
	return managed.ExternalDelete{}, nil
}

func (e *external) Disconnect(context.Context) error { return nil }
