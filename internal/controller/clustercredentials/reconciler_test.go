package clustercredentials

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	apisCluster "github.com/lansweeper-oss/provider-scylladbcloud/apis/cluster"
	cluster "github.com/lansweeper-oss/provider-scylladbcloud/apis/cluster/scylladbcloud/v1alpha1"
	clusterpc "github.com/lansweeper-oss/provider-scylladbcloud/apis/cluster/v1beta1"
	apisNamespaced "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced"
	namespaced "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced/scylladbcloud/v1alpha1"
	namespacedpc "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced/v1beta1"
	"github.com/lansweeper-oss/provider-scylladbcloud/internal/clients"
)

type testManager struct {
	manager.Manager
	kube client.Client
}

func (m testManager) GetClient() client.Client   { return m.kube }
func (m testManager) GetScheme() *runtime.Scheme { return m.kube.Scheme() }

func TestReconcilerPublishesRotatedCredentials(t *testing.T) {
	for _, scope := range []string{"ProviderConfig", "ClusterProviderConfig", "legacy"} {
		t.Run(scope, func(t *testing.T) { testReconcileScope(t, scope) })
	}
}

func testReconcileScope(t *testing.T, scope string) {
	t.Helper()
	var password atomic.Value
	password.Store("fixture-initial")
	var connectCalls atomic.Int32
	responses := map[string]string{
		"/deployment/scylla-versions":          `{"data":{"defaultScyllaVersionId":1,"scyllaVersions":[{"id":1,"version":"2025.1.0"}]}}`,
		"/deployment/cloud-providers":          `{"data":{"cloudProviders":[{"id":1,"name":"AWS"}]}}`,
		"/deployment/cloud-provider/1/regions": `{"data":{"regions":[],"instances":[]}}`,
		"/account/default":                     `{"data":{"accountId":7}}`,
		"/account/7/clusters":                  clusterList,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			t.Errorf("unexpected mutating request: %s", req.Method)
		}
		if req.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("provider did not normalize token")
		}
		w.Header().Set("Content-Type", "application/json")
		body, ok := responses[req.URL.Path]
		if req.URL.Path == "/account/7/cluster/connect" {
			connectCalls.Add(1)
			body = connection(password.Load().(string), `[{"dcName":"east","dns":["n1.test","n2.test"]}]`)
			ok = true
		}
		if !ok {
			t.Errorf("unexpected request path: %s", req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, apisCluster.AddToScheme, apisNamespaced.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(map[string]string{"token": "fixture-token\n", "endpoint": " " + srv.URL + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "provider-token", Namespace: "team-a"}, Data: map[string][]byte{"credentials": data}}
	selector := xpv2.CommonCredentialSelectors{SecretRef: &xpv2.SecretKeySelector{SecretReference: xpv2.SecretReference{Name: "provider-token", Namespace: "team-a"}, Key: "credentials"}}
	pcSpec := namespacedpc.ProviderConfigSpec{Credentials: namespacedpc.ProviderCredentials{Source: xpv2.CredentialsSourceSecret, CommonCredentialSelectors: selector}}
	cr := &namespaced.ClusterCredentials{ObjectMeta: metav1.ObjectMeta{Name: "credentials", Namespace: "team-a", UID: "fixture-uid"}}
	cr.Spec.ForProvider.ClusterID = 1234
	cr.Spec.ProviderConfigReference = &xpv2.ProviderConfigReference{Name: "default", Kind: scope}
	cr.Spec.WriteConnectionSecretToReference = &xpv2.LocalSecretReference{Name: "cql"}
	var mg resource.Managed = cr
	var pc client.Object = &namespacedpc.ProviderConfig{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: "team-a"}, Spec: pcSpec}
	gvk := namespaced.ClusterCredentialsGroupVersionKind
	if scope == "ClusterProviderConfig" {
		pc = &namespacedpc.ClusterProviderConfig{ObjectMeta: metav1.ObjectMeta{Name: "default"}, Spec: pcSpec}
	}
	if scope == "legacy" {
		legacy := &cluster.ClusterCredentials{ObjectMeta: metav1.ObjectMeta{Name: "credentials", UID: "fixture-uid"}}
		legacy.Spec.ForProvider.ClusterID = 1234
		legacy.Spec.ProviderConfigReference = &xpv2.Reference{Name: "default"}
		legacy.Spec.WriteConnectionSecretToReference = &xpv2.SecretReference{Name: "cql", Namespace: "team-a"}
		mg = legacy
		pc = &clusterpc.ProviderConfig{ObjectMeta: metav1.ObjectMeta{Name: "default"}, Spec: clusterpc.ProviderConfigSpec{Credentials: clusterpc.ProviderCredentials{Source: xpv2.CredentialsSourceSecret, CommonCredentialSelectors: selector}}}
		gvk = cluster.ClusterCredentialsGroupVersionKind
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mg, pc, secret).WithStatusSubresource(mg).Build()
	connector := &Connector{Client: kube, Setup: clients.TerraformSetupBuilder(clients.NewClientCache(time.Minute))}
	r := managed.NewReconciler(testManager{kube: kube}, resource.ManagedKind(gvk), managed.WithExternalConnector(connector))
	ctx := context.Background()
	request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(mg)}
	for i := 0; i < 2; i++ {
		if _, err := r.Reconcile(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	key := types.NamespacedName{Name: "cql", Namespace: "team-a"}
	published := &corev1.Secret{}
	if err := kube.Get(ctx, key, published); err != nil {
		t.Fatal(err)
	}
	if len(published.Data) != 5 || string(published.Data["password"]) != password.Load().(string) {
		t.Fatal("secret does not contain the five connection details")
	}
	password.Store("fixture-rotated")
	if _, err := r.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, key, published); err != nil {
		t.Fatal(err)
	}
	if string(published.Data["password"]) != password.Load().(string) {
		t.Fatal("rotated password was not published")
	}
	if connectCalls.Load() != 3 {
		t.Fatalf("want a fresh read on each reconcile, got %d", connectCalls.Load())
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(mg), mg); err != nil {
		t.Fatal(err)
	}
	status, err := json.Marshal(mg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(status), password.Load().(string)) || strings.Contains(string(status), "fixture-initial") {
		t.Fatal("resource contains a password")
	}
	if mg.GetCondition(xpv2.TypeReady).Status != corev1.ConditionTrue {
		t.Fatal("resource is not ready")
	}
	if err := kube.Delete(ctx, mg); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, request.NamespacedName, mg); !apierrors.IsNotFound(err) {
		t.Fatalf("resource was not finalized: %v", err)
	}
	if connectCalls.Load() != 3 {
		t.Fatal("deleting the resource called ScyllaDB Cloud")
	}
}
