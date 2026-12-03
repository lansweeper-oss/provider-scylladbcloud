package clustercredentials

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	cluster "github.com/lansweeper-oss/provider-scylladbcloud/apis/cluster/scylladbcloud/v1alpha1"
	namespaced "github.com/lansweeper-oss/provider-scylladbcloud/apis/namespaced/scylladbcloud/v1alpha1"
)

type transportFn func(*http.Request) (*http.Response, error)

func (f transportFn) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func observer(t *testing.T, connection, clusters string) (*external, *int) {
	t.Helper()
	calls := new(int)
	meta, err := provider.NewOfflineClient(transportFn(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			t.Errorf("unexpected mutating request: %s", req.Method)
		}
		var body string
		switch req.URL.Path {
		case "/account/0/cluster/connect":
			*calls++
			if req.URL.Query().Get("clusterId") != "1234" {
				t.Errorf("unexpected cluster ID: %s", req.URL.Query().Get("clusterId"))
			}
			body = connection
		case "/account/0/clusters":
			body = clusters
		default:
			t.Errorf("unexpected request path: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return &external{meta: meta}, calls
}

const clusterList = `{"data":{"clusters":[{"id":1234,"clusterName":"example"}]}}`

func connection(password, datacenters string) string {
	return fmt.Sprintf(`{"data":{"credentials":{"username":"scylla","password":%q},"connectDataCenters":%s}}`, password, datacenters)
}

func TestObserveDatacenterSelection(t *testing.T) {
	cases := []struct {
		name, datacenters, requested, wantDC, wantSeeds, wantErr string
	}{
		{name: "single", datacenters: `[{"dcName":"AWS_US_EAST_1","dns":["n1.example.test","","n2.example.test"]}]`, wantDC: "AWS_US_EAST_1", wantSeeds: "n1.example.test,n2.example.test"},
		{name: "named", datacenters: `[{"dcName":"east","dns":["east.test"]},{"dcName":"west","dns":["west.test"]}]`, requested: "WEST", wantDC: "west", wantSeeds: "west.test"},
		{name: "ambiguous", datacenters: `[{"dcName":"east","dns":["east.test"]},{"dcName":"west","dns":["west.test"]}]`, wantErr: "datacenter is required"},
		{name: "missing", datacenters: `[]`, wantErr: "no datacenter"},
		{name: "not found", datacenters: `[{"dcName":"east","dns":["east.test"]}]`, requested: "west", wantErr: "datacenter was not found"},
		{name: "missing DNS", datacenters: `[{"dcName":"east","dns":[""],"publicIPs":["1.2.3.4"]}]`, wantErr: "no DNS seeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := observer(t, connection("fixture-password", tc.datacenters), clusterList)
			cr := &namespaced.ClusterCredentials{}
			cr.Spec.ForProvider = namespaced.ClusterCredentialsParameters{ClusterID: 1234, Datacenter: tc.requested}
			observation, err := e.Observe(context.Background(), cr)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %q, got %v", tc.wantErr, err)
				}
				if len(observation.ConnectionDetails) != 0 {
					t.Fatal("failed observation returned credentials")
				}
				if cr.GetCondition(xpv2.TypeReady).Status != "False" {
					t.Fatal("failed observation is ready")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := map[string][]byte{"username": []byte("scylla"), "password": []byte("fixture-password"), "seeds": []byte(tc.wantSeeds), "datacenter": []byte(tc.wantDC), "clusterName": []byte("example")}
			if !reflect.DeepEqual(map[string][]byte(observation.ConnectionDetails), want) {
				t.Fatal("unexpected connection details")
			}
			if !observation.ResourceExists || !observation.ResourceUpToDate {
				t.Fatal("successful observation did not find an up-to-date resource")
			}
			if cr.Status.AtProvider.Seeds != tc.wantSeeds || cr.Status.AtProvider.Datacenter != tc.wantDC {
				t.Fatal("status does not contain selected connection information")
			}
			if cr.GetCondition(xpv2.TypeReady).Status != "True" {
				t.Fatal("successful observation is not ready")
			}
			data, err := json.Marshal(cr.Status)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "password") {
				t.Fatal("status contains a password")
			}
		})
	}
}

func TestLifecycleOnlyReads(t *testing.T) {
	e, calls := observer(t, connection("fixture-password", `[{"dcName":"east","dns":["n1.test"]}]`), clusterList)
	cr := &cluster.ClusterCredentials{}
	cr.Spec.ForProvider.ClusterID = 1234
	if _, err := e.Observe(context.Background(), cr); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatal(err)
	}
	if *calls != 3 {
		t.Fatalf("want each lifecycle operation to re-read credentials, got %d calls", *calls)
	}
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatal(err)
	}
	if *calls != 3 {
		t.Fatal("delete called the API")
	}
	cr.DeletionTimestamp = &metav1.Time{Time: metav1.Now().Time}
	c := &Connector{Setup: nil}
	deleting, err := c.Connect(context.Background(), cr)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := deleting.Observe(context.Background(), cr)
	if err != nil || observation.ResourceExists {
		t.Fatalf("deleting observer did not report absence: %v", err)
	}
}

func TestIncompleteCredentialsAndErrorsDoNotPublishSecrets(t *testing.T) {
	for name, body := range map[string]string{
		"empty password": connection("", `[{"dcName":"east","dns":["n1.test"]}]`),
		"API error":      `{"error":"fixture-password"}`,
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := observer(t, body, clusterList)
			cr := &namespaced.ClusterCredentials{}
			cr.Spec.ForProvider.ClusterID = 1234
			observation, err := e.Observe(context.Background(), cr)
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), "fixture-password") {
				t.Fatal("error includes API response content")
			}
			if len(observation.ConnectionDetails) != 0 {
				t.Fatal("error returned connection details")
			}
		})
	}
}

var _ resource.Managed = &namespaced.ClusterCredentials{}
var _ resource.Managed = &cluster.ClusterCredentials{}
