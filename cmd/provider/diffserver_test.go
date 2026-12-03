package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	diffv1alpha1 "github.com/crossplane/upjet/v2/proto/diff/v1alpha1"
	scyllaprovider "github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"k8s.io/apimachinery/pkg/util/yaml"

	"github.com/lansweeper-oss/provider-scylladbcloud/config"
)

// TestDiffServerPlan drives the diff gRPC server the way a client does, over a
// unix socket, wired exactly as main wires it. It covers a namespaced resource
// resolving a ClusterProviderConfig from its own namespace, every plan action,
// and a missing ProviderConfig.
func TestDiffServerPlan(t *testing.T) {
	ctx := context.Background()
	// A unix socket, because Serve doesn't report the port it bound when given
	// port zero. Its path is kept short: macOS limits socket paths to 104 bytes,
	// which the path t.TempDir returns can exceed.
	dir, err := os.MkdirTemp("", "diff")
	if err != nil {
		t.Fatalf("cannot create the socket directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "diff.sock")

	serveCtx, cancel := context.WithCancel(ctx)
	served := make(chan error, 1)
	tfProvider := scyllaprovider.New(ctx)
	go func() {
		served <- serveDiffServer(serveCtx, logging.NewNopLogger(), "unix", sock, config.GetProvider(tfProvider), config.GetProviderNamespaced(tfProvider))
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("the diff gRPC server failed: %v", err)
		}
	})

	conn, err := grpc.NewClient("unix://"+sock, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("cannot connect to the diff gRPC server: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := diffv1alpha1.NewPlanServiceClient(conn)

	rf2 := strings.Replace(namespacedCluster, "minNodes: 3", "minNodes: 4\n    replicationFactor: 2", 1)
	observedRF3 := strings.Replace(namespacedClusterActual, "    clusterId: 1234", "    replicationFactor: 3\n    clusterId: 1234", 1)

	type want struct {
		action  diffv1alpha1.Action
		changes map[string]string
		code    codes.Code
		err     string
	}
	cases := map[string]struct {
		desired string
		actual  string
		store   []string
		want    want
	}{
		"NamespacedClusterCredentialsStayOffline": {
			desired: strings.ReplaceAll(strings.Replace(namespacedCluster, "kind: Cluster", "kind: ClusterCredentials", 1), "    name: example\n    cloud: AWS\n    region: us-east-1\n    nodeType: i3.xlarge\n    minNodes: 3", "    clusterId: 1234"),
			store:   []string{clusterProviderConfig},
			want:    want{code: codes.NotFound, err: "is not a Terraformed resource"},
		},
		"NamespacedClusterCreateWithClusterProviderConfig": {
			desired: namespacedCluster,
			store:   []string{clusterProviderConfig},
			want: want{
				action: diffv1alpha1.Action_ACTION_CREATE,
				changes: map[string]string{
					"spec.forProvider.name":     "<unset> -> example",
					"spec.forProvider.cloud":    "<unset> -> AWS",
					"spec.forProvider.region":   "<unset> -> us-east-1",
					"spec.forProvider.nodeType": "<unset> -> i3.xlarge",
					"spec.forProvider.minNodes": "<unset> -> 3",
				},
			},
		},
		"NamespacedClusterScaleOutIsAnUpdate": {
			desired: namespacedClusterScaledOut,
			actual:  namespacedClusterActual,
			store:   []string{clusterProviderConfig},
			want: want{
				action:  diffv1alpha1.Action_ACTION_UPDATE,
				changes: map[string]string{"spec.forProvider.minNodes": "3 -> 6"},
			},
		},
		"NamespacedClusterRegionChangeIsAReplace": {
			desired: namespacedClusterMoved,
			actual:  namespacedClusterActual,
			store:   []string{clusterProviderConfig},
			want: want{
				action:  diffv1alpha1.Action_ACTION_REPLACE,
				changes: map[string]string{"spec.forProvider.region": "us-east-1 -> us-west-2 (requires replace)"},
			},
		},
		"NamespacedClusterReplicationFactorCreate": {
			desired: rf2,
			store:   []string{clusterProviderConfig},
			want: want{
				action: diffv1alpha1.Action_ACTION_CREATE,
				changes: map[string]string{
					"spec.forProvider.name":              "<unset> -> example",
					"spec.forProvider.cloud":             "<unset> -> AWS",
					"spec.forProvider.region":            "<unset> -> us-east-1",
					"spec.forProvider.nodeType":          "<unset> -> i3.xlarge",
					"spec.forProvider.minNodes":          "<unset> -> 4",
					"spec.forProvider.replicationFactor": "<unset> -> 2",
				},
			},
		},
		"NamespacedClusterReplicationFactorChangeIsAReplace": {
			desired: strings.Replace(rf2, "minNodes: 4", "minNodes: 6", 1),
			actual:  observedRF3,
			store:   []string{clusterProviderConfig},
			want: want{
				action: diffv1alpha1.Action_ACTION_REPLACE,
				changes: map[string]string{
					"spec.forProvider.minNodes":          "3 -> 6",
					"spec.forProvider.replicationFactor": "3 -> 2 (requires replace)",
				},
			},
		},
		"NamespacedClusterReplicationFactorMissingFromOldState": {
			desired: namespacedCluster,
			actual:  namespacedClusterActual,
			store:   []string{clusterProviderConfig},
			want:    want{action: diffv1alpha1.Action_ACTION_NO_OP},
		},
		"NamespacedClusterReplicationFactorOmittedKeepsObservedValue": {
			desired: namespacedCluster,
			actual:  observedRF3,
			store:   []string{clusterProviderConfig},
			want:    want{action: diffv1alpha1.Action_ACTION_NO_OP},
		},
		"NamespacedClusterReplicationFactorRejectsUnevenRacks": {
			desired: strings.Replace(rf2, "minNodes: 4", "minNodes: 3", 1),
			store:   []string{clusterProviderConfig},
			want:    want{code: codes.Internal, err: "min_nodes must be a multiple of replication_factor (2), got 3"},
		},
		"NamespacedClusterReplicationFactorRejectsTooManyZones": {
			desired: strings.Replace(rf2, "    replicationFactor: 2", "    replicationFactor: 2\n    availabilityZoneIds: [use1-az1, use1-az4, use1-az5]", 1),
			store:   []string{clusterProviderConfig},
			want:    want{code: codes.Internal, err: "availability_zone_ids must have at most replication_factor (2) zones, got 3"},
		},
		"ClusterAllowListRuleUpdate": {
			desired: clusterAllowListRuleOtherCluster,
			actual:  clusterAllowListRuleActual,
			store:   []string{legacyProviderConfig},
			want: want{
				action:  diffv1alpha1.Action_ACTION_UPDATE,
				changes: map[string]string{"spec.forProvider.clusterId": "1234 -> 5678"},
			},
		},
		"ClusterAllowListRuleReplace": {
			desired: clusterAllowListRuleOtherCIDR,
			actual:  clusterAllowListRuleActual,
			store:   []string{legacyProviderConfig},
			want: want{
				action:  diffv1alpha1.Action_ACTION_REPLACE,
				changes: map[string]string{"spec.forProvider.cidrBlock": "203.0.113.10/32 -> 203.0.113.20/32 (requires replace)"},
			},
		},
		"ClusterAllowListRuleNoOp": {
			desired: clusterAllowListRuleActual,
			actual:  clusterAllowListRuleActual,
			store:   []string{legacyProviderConfig},
			want:    want{action: diffv1alpha1.Action_ACTION_NO_OP},
		},
		"MissingProviderConfig": {
			desired: missingProviderConfigCluster,
			store:   []string{clusterProviderConfig},
			want:    want{code: codes.Internal, err: "cannot get referenced ProviderConfig"},
		},
	}
	initProviderCreate := cases["NamespacedClusterReplicationFactorCreate"]
	initProviderCreate.desired = strings.Replace(rf2, "    replicationFactor: 2", "  initProvider:\n    replicationFactor: 2", 1)
	cases["NamespacedClusterReplicationFactorInitProviderCreate"] = initProviderCreate
	for name, tc := range cases {
		if !strings.HasPrefix(name, "NamespacedClusterReplicationFactor") {
			continue
		}
		toClusterScope := strings.NewReplacer("scylladbcloud.m.crossplane.io", "scylladbcloud.crossplane.io", "    kind: ClusterProviderConfig\n", "", "  namespace: team-a\n", "")
		tc.desired = toClusterScope.Replace(tc.desired)
		tc.actual = toClusterScope.Replace(tc.actual)
		tc.store = []string{legacyProviderConfig}
		cases[strings.TrimPrefix(name, "Namespaced")] = tc
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := &diffv1alpha1.PlanRequest{
				DesiredResource: asStruct(t, tc.desired),
				ActualResource:  asStruct(t, tc.actual),
			}
			for _, m := range tc.store {
				req.KubernetesObjectStore = append(req.KubernetesObjectStore, asStruct(t, m))
			}

			callCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			rsp, err := client.Plan(callCtx, req, grpc.WaitForReady(true))
			if tc.want.err != "" {
				if err == nil {
					t.Fatalf("want the plan to fail with %q, got response: %s", tc.want.err, protojson.Format(rsp))
				}
				if st := status.Convert(err); st.Code() != tc.want.code || !strings.Contains(st.Message(), tc.want.err) {
					t.Fatalf("want a %s error containing %q, got %s: %s", tc.want.code, tc.want.err, st.Code(), st.Message())
				}
				return
			}
			if err != nil {
				t.Fatalf("cannot plan: %v", err)
			}
			if got := rsp.GetAction(); got != tc.want.action {
				t.Errorf("action: want %s, got %s\nfull response: %s", tc.want.action, got, protojson.Format(rsp))
			}
			if got := declaredChanges(rsp); !equalChanges(got, tc.want.changes) {
				t.Errorf("changes to the declared fields:\nwant %v\ngot  %v\nfull response: %s", tc.want.changes, got, protojson.Format(rsp))
			}
		})
	}
}

// collectionIndex matches the index of a collection element in a field path.
// A set element is indexed by the hash of its content, which no expectation
// should spell out, so indices are rendered as [*] instead.
var collectionIndex = regexp.MustCompile(`\[\d+\]`)

// declaredChanges renders the changes a plan reports for the fields the desired
// resource declares, as field to "actual -> planned". The changes the Terraform
// provider contributes on its own, such as computed values on a create, are
// left out, so that an upstream bump changing a default doesn't fail here.
func declaredChanges(rsp *diffv1alpha1.PlanResponse) map[string]string {
	changes := map[string]string{}
	for _, c := range rsp.GetChanges() {
		if c.GetOrigin() != diffv1alpha1.Origin_ORIGIN_DESIRED_STATE {
			continue
		}
		change := renderValue(c.GetActual()) + " -> " + renderValue(c.GetPlanned())
		if c.GetRequiresReplace() {
			change += " (requires replace)"
		}
		changes[collectionIndex.ReplaceAllString(c.GetField(), "[*]")] = change
	}
	return changes
}

func equalChanges(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func renderValue(v *diffv1alpha1.FieldValue) string {
	switch {
	case v == nil:
		return "<unset>"
	case v.GetValue() != nil:
		return fmt.Sprintf("%v", v.GetValue().AsInterface())
	default:
		return v.GetAbsence().String()
	}
}

// asStruct converts a YAML manifest into the protobuf Struct a plan request
// carries it as. An empty manifest converts to nil, which is how a request says
// that the resource doesn't exist yet.
func asStruct(t *testing.T, manifest string) *structpb.Struct {
	t.Helper()
	if manifest == "" {
		return nil
	}
	j, err := yaml.ToJSON([]byte(manifest))
	if err != nil {
		t.Fatalf("cannot convert the manifest to JSON: %v", err)
	}
	s := &structpb.Struct{}
	if err := s.UnmarshalJSON(j); err != nil {
		t.Fatalf("cannot convert the manifest to a protobuf Struct: %v", err)
	}
	return s
}
