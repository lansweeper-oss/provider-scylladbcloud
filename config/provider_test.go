package config

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	ujconfig "github.com/crossplane/upjet/v2/pkg/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
)

// expectedKinds maps every Terraform resource to the Kind it must have in the
// single "scylladbcloud" short group.
var expectedKinds = map[string]string{
	"scylladbcloud_allowlist_rule":     "AllowListRule",
	"scylladbcloud_cluster":            "Cluster",
	"scylladbcloud_cluster_connection": "ClusterConnection",
	"scylladbcloud_serverless_cluster": "ServerlessCluster",
	"scylladbcloud_vpc_peering":        "VpcPeering",
}

func TestVpcPeeringExamplesUseCurrentCIDRField(t *testing.T) {
	for scope, p := range map[string]*ujconfig.Provider{"Cluster": GetProvider(provider.New(context.Background())), "Namespaced": GetProviderNamespaced(provider.New(context.Background()))} {
		t.Run(scope, func(t *testing.T) {
			examples := p.Resources["scylladbcloud_vpc_peering"].MetaResource.Examples
			if len(examples) == 0 {
				t.Fatal("no examples for scylladbcloud_vpc_peering")
			}
			for i, e := range examples {
				params := e.Paved.UnstructuredContent()
				if _, ok := params["peer_cidr_block"]; ok {
					t.Errorf("example %d still has peer_cidr_block: %v", i, params)
				}
			}
			got := examples[0].Paved.UnstructuredContent()["peer_cidr_blocks"]
			want := []any{"192.168.0.0/16"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("example 0 peer_cidr_blocks: want %v, got %v", want, got)
			}
		})
	}
}

func TestResourceGroupsAndKinds(t *testing.T) {
	providers := map[string]struct {
		provider  *ujconfig.Provider
		rootGroup string
	}{
		"Cluster":    {provider: GetProvider(provider.New(context.Background())), rootGroup: "scylladbcloud.crossplane.io"},
		"Namespaced": {provider: GetProviderNamespaced(provider.New(context.Background())), rootGroup: "scylladbcloud.m.crossplane.io"},
	}

	for scope, tc := range providers {
		t.Run(scope, func(t *testing.T) {
			if tc.provider.RootGroup != tc.rootGroup {
				t.Errorf("RootGroup: want %q, got %q", tc.rootGroup, tc.provider.RootGroup)
			}
			if len(tc.provider.Resources) != len(expectedKinds) {
				t.Errorf("want %d resources, got %d", len(expectedKinds), len(tc.provider.Resources))
			}
			for name, kind := range expectedKinds {
				r, ok := tc.provider.Resources[name]
				if !ok {
					t.Errorf("resource %q not found", name)
					continue
				}
				if r.ShortGroup != resourcePrefix {
					t.Errorf("%s ShortGroup: want %q, got %q", name, resourcePrefix, r.ShortGroup)
				}
				if r.Kind != kind {
					t.Errorf("%s Kind: want %q, got %q", name, kind, r.Kind)
				}
				if r.TerraformResource == nil {
					t.Errorf("%s: TerraformResource is nil, want the in-process SDKv2 resource", name)
				}
			}
		})
	}
}

func TestClusterMinimumNodesValidation(t *testing.T) {
	for scope, p := range map[string]*ujconfig.Provider{"Cluster": GetProvider(provider.New(context.Background())), "Namespaced": GetProviderNamespaced(provider.New(context.Background()))} {
		t.Run(scope, func(t *testing.T) {
			for nodes, wantError := range map[int]bool{2: true, 4: false} {
				c := terraform.NewResourceConfigRaw(map[string]any{
					"name":               "example",
					"cloud":              "AWS",
					"region":             "us-east-1",
					"node_type":          "i3.xlarge",
					"min_nodes":          nodes,
					"replication_factor": 2,
				})
				diagnostics := p.Resources["scylladbcloud_cluster"].TerraformResource.Validate(c)
				if diagnostics.HasError() != wantError {
					t.Errorf("min_nodes=%d: want error %v, got %v", nodes, wantError, diagnostics)
				}
			}
		})
	}
}

// Both scopes are built over one upstream provider instance, and their
// TerraformResource is that instance's ResourcesMap entry. Building the scopes
// must therefore leave the upstream schemas untouched; a configurator that
// edits a schema non-idempotently (e.g. appends to a description) breaks this.
func TestScopesShareTheTerraformProvider(t *testing.T) {
	ctx := context.Background()
	shared := provider.New(ctx)
	scopes := map[string]*ujconfig.Provider{
		"Cluster":    GetProvider(shared),
		"Namespaced": GetProviderNamespaced(shared),
	}
	untouched := provider.New(ctx)

	for scope, pc := range scopes {
		for name, r := range pc.Resources {
			if r.TerraformResource != shared.ResourcesMap[name] {
				t.Errorf("%s %s: want the shared instance's resource", scope, name)
			}
			if got, want := coreSchema(t, r.TerraformResource), coreSchema(t, untouched.ResourcesMap[name]); got != want {
				t.Errorf("%s %s: building the scopes changed the upstream schema", scope, name)
			}
		}
	}
}

func coreSchema(t *testing.T, r *schema.Resource) string {
	t.Helper()
	b, err := json.Marshal(r.CoreConfigSchema())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
