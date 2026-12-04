package clients

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/scylladb/terraform-provider-scylladbcloud/pkg/provider"
)

// One datacenter with DNS names and one without, which falls back to the public IPs.
const connectBody = `{"data":{"broadcastType":"PUBLIC","credentials":{"username":"scylla","password":"generated"},` +
	`"connectDataCenters":[{"dcName":"dc1","dns":["node-0.example"],"publicIPs":["192.0.2.1"]},` +
	`{"dcName":"dc2","publicIPs":["192.0.2.2"],"privateIPs":["10.0.0.2"]}]}}`

// fakeCQL is a cluster whose default user logs in with working.
type fakeCQL struct {
	working   string
	changeErr error
	hosts     []string
	calls     []string
}

func (f *fakeCQL) Login(_ context.Context, hosts []string, _, password string) error {
	f.hosts, f.calls = hosts, append(f.calls, "login "+password)
	if password != f.working {
		return errors.New("bad credentials")
	}
	return nil
}

func (f *fakeCQL) ChangePassword(_ context.Context, _ []string, _, current, desired string) error {
	f.calls = append(f.calls, "change "+current+" to "+desired)
	if f.changeErr == nil && current != f.working {
		f.changeErr = errors.New("bad credentials")
	}
	if f.changeErr != nil {
		return f.changeErr
	}
	f.working = desired
	return nil
}

// clusterResource is a cluster resource whose upstream ops only set its ID, and count its updates.
func clusterResource(cql provider.CQLClient, updates *int) *schema.Resource {
	setID := func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
		d.SetId("42")
		_ = d.Set("cluster_id", 42)
		return nil
	}
	r := &schema.Resource{
		Schema:        map[string]*schema.Schema{"cluster_id": {Type: schema.TypeInt, Computed: true}},
		CreateContext: setID,
		ReadContext:   setID,
		UpdateContext: func(_ context.Context, _ *schema.ResourceData, _ any) diag.Diagnostics {
			*updates++
			return nil
		},
	}
	provider.AddCQLCredentials(r, cql)
	return r
}

// connectClient serves body as every API response: tests only call the connect endpoint.
func connectClient(t *testing.T, body string) any {
	t.Helper()
	meta, err := provider.NewOfflineClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	if err != nil {
		t.Fatalf("cannot build the offline client: %v", err)
	}
	return meta
}

func TestCQLPasswordDiff(t *testing.T) {
	tests := map[string]struct {
		id, current, desired string
		want                 string // the planned cql_password, "" for no change
	}{
		"plans the desired password":       {id: "42", current: "generated", desired: "new", want: "new"},
		"plans a password lost on restart": {id: "42", desired: "new", want: "new"},
		"leaves a matching password alone": {id: "42", current: "new", desired: "new"},
		"leaves the password without one":  {id: "42", current: "generated"},
		"waits for the cluster to exist":   {desired: "new"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := clusterResource(nil, new(int))
			state := &terraform.InstanceState{ID: tt.id, Attributes: map[string]string{"cql_password": tt.current}}
			diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]any{"password": tt.desired}), nil)
			if err != nil {
				t.Fatalf("diff: %v", err)
			}
			var got string
			if diff != nil && diff.Attributes["cql_password"] != nil {
				got = diff.Attributes["cql_password"].New
			}
			if got != tt.want {
				t.Errorf("planned cql_password: want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestCQLPasswordChange(t *testing.T) {
	tests := map[string]struct {
		current   string // cql_password in the state
		working   string // the password the cluster accepts
		changeErr error
		noCQL     bool
		wantCalls []string
		wantErr   bool
	}{
		"changes the current password": {
			current: "old", working: "old", wantCalls: []string{"login new", "change old to new"},
		},
		"changes the generated password when the current one is unknown": {
			working: "generated", wantCalls: []string{"login new", "change generated to new"},
		},
		"skips a password already changed": {current: "old", working: "new", wantCalls: []string{"login new"}},
		"stops the update when the change fails": {
			current: "old", working: "old", changeErr: errors.New("timed out"),
			wantCalls: []string{"login new", "change old to new"}, wantErr: true,
		},
		"fails without a CQL client": {current: "old", noCQL: true, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cql := &fakeCQL{working: tt.working, changeErr: tt.changeErr}
			var client provider.CQLClient = cql
			if tt.noCQL {
				client = nil // not a nil *fakeCQL, which would be a non-nil interface
			}
			var updates int
			r := clusterResource(client, &updates)
			meta := connectClient(t, connectBody)
			state := &terraform.InstanceState{ID: "42", Attributes: map[string]string{
				"id": "42", "cluster_id": "42", "cql_username": "scylla", "cql_password": tt.current,
			}}
			diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]any{"password": "new"}), meta)
			if err != nil {
				t.Fatalf("diff: %v", err)
			}

			newState, diags := r.Apply(context.Background(), state, diff, meta)

			if diags.HasError() != tt.wantErr {
				t.Fatalf("want error %t, got %v", tt.wantErr, diags)
			}
			if !slices.Equal(cql.calls, tt.wantCalls) {
				t.Errorf("CQL calls: want %q, got %q", tt.wantCalls, cql.calls)
			}
			if want := []string{"node-0.example", "192.0.2.2"}; cql.calls != nil && !slices.Equal(cql.hosts, want) {
				t.Errorf("hosts: want %q, got %q", want, cql.hosts)
			}
			// A failed change must neither run the upstream update nor record the desired password.
			want, wantUpdates := "new", 1
			if tt.wantErr {
				want, wantUpdates = tt.current, 0
			}
			if got := newState.Attributes["cql_password"]; got != want || updates != wantUpdates {
				t.Errorf("want cql_password %q after %d updates, got %q after %d", want, wantUpdates, got, updates)
			}
		})
	}
}

// The read and the create find the password unset. With a desired password set, they must never keep
// the generated one, so that the connection secret never publishes it.
func TestCQLPasswordRead(t *testing.T) {
	tests := map[string]struct {
		desired, working, want string
		create                 bool
	}{
		"keeps the desired password that logs in":                 {desired: "new", working: "new", want: "new"},
		"leaves the password unset until the desired one logs in": {desired: "new", working: "generated"},
		"keeps the generated password without a desired one":      {working: "generated", want: "generated"},
		// The create doesn't log in: the first update after it changes the password.
		"leaves the password unset on create": {desired: "new", working: "new", create: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := clusterResource(&fakeCQL{working: tt.working}, new(int))
			d := r.TestResourceData()
			_ = d.Set("password", tt.desired)
			var op func(context.Context, *schema.ResourceData, any) diag.Diagnostics = r.ReadContext
			if tt.create {
				op = r.CreateContext
			}

			if diags := op(context.Background(), d, connectClient(t, connectBody)); diags.HasError() {
				t.Fatalf("diags: %v", diags)
			}
			if u, p := d.Get("cql_username"), d.Get("cql_password"); u != "scylla" || p != tt.want {
				t.Errorf("credentials: want %q/%q, got %q/%q", "scylla", tt.want, u, p)
			}
		})
	}
}

// TestCQLPasswordRotationAgainstScylla runs the rotation against a real ScyllaDB, with only the connect
// endpoint faked. It needs a node with a superuser "scylla" whose password is "generated":
//
//	docker run -d --name scylla -p 127.0.0.1:19042:9042 scylladb/scylla --smp 1 --memory 750M \
//	  --overprovisioned 1 --developer-mode 1 --authenticator PasswordAuthenticator --maintenance-socket workdir
//	docker exec scylla cqlsh /var/lib/scylla/cql.m -e \
//	  "CREATE ROLE scylla WITH SUPERUSER = true AND LOGIN = true AND PASSWORD = 'generated'"
//	CQL_TEST_HOST=127.0.0.1:19042 go test ./internal/clients/ -run AgainstScylla
func TestCQLPasswordRotationAgainstScylla(t *testing.T) {
	host := os.Getenv("CQL_TEST_HOST")
	if host == "" {
		t.Skip("CQL_TEST_HOST is not set")
	}
	ctx, cql := context.Background(), CQLClient{}
	meta := connectClient(t, `{"data":{"credentials":{"username":"scylla","password":"generated"},`+
		`"connectDataCenters":[{"dcName":"dc1","dns":["`+host+`"]}]}}`)
	r := clusterResource(cql, new(int))
	state := &terraform.InstanceState{ID: "42", Attributes: map[string]string{"id": "42", "cluster_id": "42"}}

	// Like a reconcile: refresh, plan against the desired password, apply.
	reconcile := func(desired string) {
		t.Helper()
		var diags diag.Diagnostics
		if state, diags = r.RefreshWithoutUpgrade(ctx, state, meta); diags.HasError() {
			t.Fatalf("read: %v", diags)
		}
		diff, err := r.Diff(ctx, state, terraform.NewResourceConfigRaw(map[string]any{"password": desired}), meta)
		if err != nil {
			t.Fatalf("diff: %v", err)
		}
		if diff != nil && !diff.Empty() {
			if state, diags = r.Apply(ctx, state, diff, meta); diags.HasError() {
				t.Fatalf("apply: %v", diags)
			}
		}
		if got := state.Attributes["cql_password"]; got != desired {
			t.Fatalf("cql_password: want %q, got %q", desired, got)
		}
		if err := cql.Login(ctx, []string{host}, "scylla", desired); err != nil {
			t.Fatalf("the %q password doesn't log in: %v", desired, err)
		}
	}
	reconcile("generated")                   // the desired password is the generated one: nothing to change
	reconcile(`it's "first"; --`)            // changed from the generated one
	reconcile("second")                      // changed from the last known one
	delete(state.Attributes, "cql_password") // a provider restart loses it
	reconcile("second")                      // the read finds the desired one working
	reconcile("generated")                   // back, so the test can run again
}
