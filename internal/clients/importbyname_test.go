package clients

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
)

func TestAddImportByName(t *testing.T) {
	const listURI = "/account/0/clusters?enriched=true"
	tests := map[string]struct {
		id        string
		clusters  string
		wantCalls []string
		wantID    string
		wantRead  bool
		wantErr   bool
	}{
		"reads a numeric ID as is": {id: "42", wantID: "42", wantRead: true},
		"resolves a name": {
			id:        "prod",
			clusters:  `[{"id":41,"clusterName":"dev","status":"ACTIVE"},{"id":42,"clusterName":"prod","status":"ACTIVE"}]`,
			wantCalls: []string{listURI}, wantID: "42", wantRead: true,
		},
		"skips deleted clusters": {
			id:        "prod",
			clusters:  `[{"id":40,"clusterName":"prod","status":"DELETED"},{"id":42,"clusterName":"prod","status":"ACTIVE"}]`,
			wantCalls: []string{listURI}, wantID: "42", wantRead: true,
		},
		"reports an unknown name as missing": {
			id:        "prod",
			clusters:  `[{"id":40,"clusterName":"prod","status":"DELETED"}]`,
			wantCalls: []string{listURI}, wantID: "",
		},
		"refuses an ambiguous name": {
			id:        "prod",
			clusters:  `[{"id":41,"clusterName":"prod","status":"ACTIVE"},{"id":42,"clusterName":"prod","status":"ACTIVE"}]`,
			wantCalls: []string{listURI}, wantID: "prod", wantErr: true,
		},
		"refuses to report missing when clusters were unreadable": {
			id:        "prod",
			clusters:  `[{"error":{"code":"000000"}}]`,
			wantCalls: []string{listURI}, wantID: "prod", wantErr: true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var readID string
			r := &schema.Resource{
				Schema: map[string]*schema.Schema{"name": {Type: schema.TypeString, Optional: true}},
				ReadContext: func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
					readID = d.Id()
					return nil
				},
			}
			provider.AddImportByName(r)
			var calls []string
			meta, err := provider.NewOfflineClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.URL.RequestURI())
				body := `{"data":{"clusters":` + tt.clusters + `}}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			}))
			if err != nil {
				t.Fatalf("cannot build the offline client: %v", err)
			}
			d := r.TestResourceData()
			d.SetId(tt.id)

			diags := r.ReadContext(context.Background(), d, meta)

			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("API calls: want %q, got %q", tt.wantCalls, calls)
			}
			if d.Id() != tt.wantID {
				t.Errorf("ID: want %q, got %q", tt.wantID, d.Id())
			}
			if (readID != "") != tt.wantRead || (tt.wantRead && readID != tt.wantID) {
				t.Errorf("upstream read: want called %t with %q, got %q", tt.wantRead, tt.wantID, readID)
			}
			if diags.HasError() != tt.wantErr {
				t.Errorf("want error %t, got %v", tt.wantErr, diags)
			}
		})
	}
}

// The provider every caller builds must resolve names for both cluster kinds.
func TestNewResolvesClusterNames(t *testing.T) {
	for _, resource := range []string{"scylladbcloud_cluster", "scylladbcloud_serverless_cluster"} {
		t.Run(resource, func(t *testing.T) {
			r := provider.New(context.Background()).ResourcesMap[resource]
			var calls []string
			meta, err := provider.NewOfflineClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.URL.RequestURI())
				body := `{"data":{"clusters":[]}}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			}))
			if err != nil {
				t.Fatalf("cannot build the offline client: %v", err)
			}
			d := r.TestResourceData()
			d.SetId("prod")

			if diags := r.ReadContext(context.Background(), d, meta); diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if want := []string{"/account/0/clusters?enriched=true"}; !slices.Equal(calls, want) || d.Id() != "" {
				t.Errorf("want only the cluster list and no ID, got calls %q and ID %q", calls, d.Id())
			}
		})
	}
}
