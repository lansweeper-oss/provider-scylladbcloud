package clients

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
)

const connectBody = `{"data":{"broadcastType":"PUBLIC","credentials":{"username":"scylla","password":"generated"},` +
	`"connectDataCenters":[{"dcName":"dc1","dns":["node-0.example"],"publicIPs":["192.0.2.1"]},` +
	`{"dcName":"dc2","publicIPs":["192.0.2.2"],"privateIPs":["10.0.0.2"]}]}}`

// fakeCQL is a cluster whose default user logs in with working.
type fakeCQL struct {
	working   string
	changeErr error
	calls     []string
}

func (f *fakeCQL) Login(_ context.Context, hosts []string, username, password string) error {
	f.calls = append(f.calls, "login "+password+" on "+strings.Join(hosts, ","))
	if username != "scylla" || password != f.working {
		return errors.New("bad credentials")
	}
	return nil
}

func (f *fakeCQL) ChangePassword(_ context.Context, _ []string, _, current, desired string) error {
	f.calls = append(f.calls, "change "+current+" to "+desired)
	if f.changeErr != nil {
		return f.changeErr
	}
	if current != f.working {
		return errors.New("bad credentials")
	}
	f.working = desired
	return nil
}

// clusterResource is a cluster resource whose upstream read and update only record that they ran.
func clusterResource(cql provider.CQLClient, ops *[]string) *schema.Resource {
	r := &schema.Resource{
		Schema: map[string]*schema.Schema{
			"cluster_id": {Type: schema.TypeInt, Computed: true},
			"min_nodes":  {Type: schema.TypeInt, Optional: true},
		},
		ReadContext: func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
			*ops = append(*ops, "read")
			_ = d.Set("cluster_id", 42)
			return nil
		},
		UpdateContext: func(_ context.Context, _ *schema.ResourceData, _ any) diag.Diagnostics {
			*ops = append(*ops, "update")
			return nil
		},
	}
	provider.AddCQLCredentials(r, cql)
	return r
}

func connectClient(t *testing.T) any {
	t.Helper()
	meta, err := provider.NewOfflineClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(connectBody)), Request: req}, nil
	}))
	if err != nil {
		t.Fatalf("cannot build the offline client: %v", err)
	}
	return meta
}

func TestCQLPasswordDiff(t *testing.T) {
	tests := map[string]struct {
		id, current, desired string
		wantPassword         string // the planned cql_password, "" for no change
	}{
		"plans the desired password":       {id: "42", current: "generated", desired: "new", wantPassword: "new"},
		"leaves a matching password alone": {id: "42", current: "new", desired: "new"},
		"leaves the password without one":  {id: "42", current: "generated"},
		"waits for the cluster to exist":   {desired: "new"},
		"plans a password lost on restart": {id: "42", desired: "new", wantPassword: "new"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var ops []string
			r := clusterResource(nil, &ops)
			state := &terraform.InstanceState{ID: tt.id, Attributes: map[string]string{"cql_password": tt.current}}
			cfg := terraform.NewResourceConfigRaw(map[string]any{"password": tt.desired})

			diff, err := r.Diff(context.Background(), state, cfg, nil)
			if err != nil {
				t.Fatalf("diff: %v", err)
			}
			var got string
			if diff != nil && diff.Attributes["cql_password"] != nil {
				got = diff.Attributes["cql_password"].New
			}
			if got != tt.wantPassword {
				t.Errorf("planned cql_password: want %q, got %q", tt.wantPassword, got)
			}
		})
	}
}

func TestCQLPasswordChange(t *testing.T) {
	const hosts = "node-0.example,192.0.2.2"
	tests := map[string]struct {
		current   string // cql_password in the state
		working   string // the password the cluster accepts
		changeErr error
		noCQL     bool
		wantCalls []string
		wantOps   []string
		wantErr   bool
	}{
		"changes the current password": {
			current: "old", working: "old",
			wantCalls: []string{"login new on " + hosts, "change old to new"}, wantOps: []string{"update"},
		},
		"changes the generated password when the current one is unknown": {
			working:   "generated",
			wantCalls: []string{"login new on " + hosts, "change generated to new"}, wantOps: []string{"update"},
		},
		"skips a password already changed": {
			current: "old", working: "new",
			wantCalls: []string{"login new on " + hosts}, wantOps: []string{"update"},
		},
		"stops the update when the change fails": {
			current: "old", working: "old", changeErr: errors.New("timed out"),
			wantCalls: []string{"login new on " + hosts, "change old to new"}, wantErr: true,
		},
		"fails without a CQL client": {current: "old", noCQL: true, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var ops []string
			cql := &fakeCQL{working: tt.working, changeErr: tt.changeErr}
			var client provider.CQLClient = cql
			if tt.noCQL {
				client = nil
			}
			r := clusterResource(client, &ops)
			meta := connectClient(t)
			state := &terraform.InstanceState{ID: "42", Attributes: map[string]string{
				"id": "42", "cluster_id": "42", "cql_username": "scylla", "cql_password": tt.current,
			}}
			cfg := terraform.NewResourceConfigRaw(map[string]any{"password": "new"})
			diff, err := r.Diff(context.Background(), state, cfg, meta)
			if err != nil {
				t.Fatalf("diff: %v", err)
			}

			newState, diags := r.Apply(context.Background(), state, diff, meta)

			if !slices.Equal(cql.calls, tt.wantCalls) {
				t.Errorf("CQL calls: want %q, got %q", tt.wantCalls, cql.calls)
			}
			if !slices.Equal(ops, tt.wantOps) {
				t.Errorf("upstream ops: want %q, got %q", tt.wantOps, ops)
			}
			if diags.HasError() != tt.wantErr {
				t.Fatalf("want error %t, got %v", tt.wantErr, diags)
			}
			// A failed change must not record the desired password as the working one.
			want := "new"
			if tt.wantErr {
				want = tt.current
			}
			if got := newState.Attributes["cql_password"]; got != want {
				t.Errorf("cql_password: want %q, got %q", want, got)
			}
		})
	}
}

// The read finds the password unset after a create or a restart. With a desired password set,
// it must never keep the generated one, so that the connection secret never publishes it.
func TestCQLPasswordRead(t *testing.T) {
	tests := map[string]struct {
		desired string
		working string
		noCQL   bool
		want    string
	}{
		"keeps the desired password that logs in":                 {desired: "new", working: "new", want: "new"},
		"leaves the password unset until the desired one logs in": {desired: "new", working: "generated"},
		"leaves the password unset without CQL":                   {desired: "new", working: "new", noCQL: true},
		"keeps a desired password that is the generated one":      {desired: "generated", noCQL: true, want: "generated"},
		"keeps the generated password without a desired one":      {working: "generated", want: "generated"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var ops []string
			var client provider.CQLClient = &fakeCQL{working: tt.working}
			if tt.noCQL {
				client = nil
			}
			r := clusterResource(client, &ops)
			d := r.TestResourceData()
			d.SetId("42")
			_ = d.Set("password", tt.desired)

			if diags := r.ReadContext(context.Background(), d, connectClient(t)); diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if got := d.Get("cql_password"); got != tt.want {
				t.Errorf("cql_password: want %q, got %q", tt.want, got)
			}
			if got := d.Get("cql_username"); got != "scylla" {
				t.Errorf("cql_username: want %q, got %q", "scylla", got)
			}
		})
	}
}

// The create runs without a CQL client: a new cluster with a desired password publishes none
// until the first update changes it.
func TestCQLPasswordCreate(t *testing.T) {
	r := &schema.Resource{
		Schema: map[string]*schema.Schema{"cluster_id": {Type: schema.TypeInt, Computed: true}},
		CreateContext: func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
			d.SetId("42")
			_ = d.Set("cluster_id", 42)
			return nil
		},
	}
	provider.AddCQLCredentials(r, &fakeCQL{working: "new"})
	d := r.TestResourceData()
	_ = d.Set("password", "new")

	if diags := r.CreateContext(context.Background(), d, connectClient(t)); diags.HasError() {
		t.Fatalf("create: %v", diags)
	}
	if got := d.Get("cql_password"); got != "" {
		t.Errorf("cql_password: want it unset, got %q", got)
	}
}
