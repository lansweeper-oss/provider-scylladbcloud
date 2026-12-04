package config

import (
	"net/url"
	"strings"

	"github.com/crossplane/upjet/v2/pkg/config"
)

// kindOverrides places every resource in the single "scylladbcloud" short
// group. Upjet's default would split multi-word names into their own groups,
// e.g. scylladbcloud_vpc_peering => vpc.scylladbcloud.crossplane.io/Peering.
var kindOverrides = map[string]string{
	"scylladbcloud_allowlist_rule":     "AllowListRule",
	"scylladbcloud_cluster_connection": "ClusterConnection",
	"scylladbcloud_serverless_cluster": "ServerlessCluster",
	"scylladbcloud_vpc_peering":        "VpcPeering",
}

// Configure adds resource-specific overrides to the provider configuration.
func Configure(p *config.Provider) {
	for name, kind := range kindOverrides {
		p.AddResourceConfigurator(name, func(r *config.Resource) {
			r.ShortGroup = resourcePrefix
			r.Kind = kind
		})
	}
	p.AddResourceConfigurator("scylladbcloud_allowlist_rule", referenceClusterID)
	p.AddResourceConfigurator("scylladbcloud_cluster_connection", referenceClusterID)
	p.AddResourceConfigurator("scylladbcloud_cluster_connection", referenceClusterDatacenter)
	p.AddResourceConfigurator("scylladbcloud_vpc_peering", referenceClusterID)
	p.AddResourceConfigurator("scylladbcloud_vpc_peering", referenceClusterDatacenter)
	p.AddResourceConfigurator("scylladbcloud_cluster", func(r *config.Resource) {
		r.Sensitive.AdditionalConnectionDetailsFn = cqlConnectionDetails
		// The upstream docs don't cover these attributes, which the provider shim adds,
		// so Upjet would otherwise borrow the doc of a suffix, e.g. "name".
		// An empty doc stops that and leaves only the schema description,
		// which Upjet would otherwise print twice.
		for _, attr := range []string{"cql_username", "password"} {
			r.MetaResource.ArgumentDocs[attr] = ""
		}
	})
}

// cqlConnectionDetails publishes what a CQL client needs under plain keys, on top of the
// attribute.cql_password and attribute.password keys Upjet adds for the sensitive attributes.
// Upjet can't leave attribute.password out: the same mapping loads passwordSecretRef
// into the Terraform state, and connection details can only be added to.
// That's the output of the scylladbcloud_cql_auth data source, plus the CA certificate for TLS connections.
// Empty values are skipped, e.g. ca.crt when in-transit encryption is disabled.
func cqlConnectionDetails(attr map[string]any) (map[string][]byte, error) {
	names, _ := attr["node_dns_names"].([]any)
	var seeds []string
	for _, n := range names {
		// Nodes without a DNS name report "", which must not end up as an empty seed.
		if s, _ := n.(string); s != "" {
			seeds = append(seeds, s)
		}
	}
	conn := map[string][]byte{}
	for key, v := range map[string]any{
		"username":    attr["cql_username"],
		"password":    attr["cql_password"],
		"ca.crt":      attr["ca_certificate"],
		"seeds":       strings.Join(seeds, ","),
		"datacenter":  attr["datacenter"],
		"clusterName": attr["name"],
	} {
		if s, _ := v.(string); s != "" {
			conn[key] = []byte(s)
		}
	}
	if conn["username"] != nil && conn["password"] != nil && len(seeds) > 0 {
		conn["connectionString"] = []byte(cqlURI(string(conn["username"]), string(conn["password"]), seeds))
	}
	return conn, nil
}

// cqlPort is the plain CQL port.
// shortcut: always 9042, while TLS clients may need 9142; derive it from ca_certificate if they do.
const cqlPort = "9042"

// cqlURI builds cassandra://user:password@host:9042,host:9042. The user and password are fully
// percent-encoded (everything but unreserved characters): url.UserPassword would leave "," and ";" as
// they are, and those break clients that split the host list.
func cqlURI(username, password string, seeds []string) string {
	hosts := make([]string, len(seeds))
	for i, s := range seeds {
		hosts[i] = s + ":" + cqlPort
	}
	return "cassandra://" + escapeUserinfo(username) + ":" + escapeUserinfo(password) + "@" + strings.Join(hosts, ",")
}

// escapeUserinfo percent-encodes everything but unreserved characters. QueryEscape already does that,
// except that it writes a space as "+", which userinfo would read as a literal plus.
func escapeUserinfo(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// referenceClusterID lets cluster_id be resolved from a Cluster. A Cluster's
// Terraform ID is its numeric cluster ID, so the ID extractor yields it.
//
// cluster_id is a Terraform TypeInt (Go *int64), and angryjet only emits
// string and float64 conversions for references, so apis/generate.go rewrites
// the generated resolvers to use the int64 helpers.
func referenceClusterID(r *config.Resource) {
	r.References["cluster_id"] = config.Reference{
		TerraformName: "scylladbcloud_cluster",
		Extractor:     `github.com/crossplane/upjet/v2/pkg/resource.ExtractResourceID()`,
	}
}

// referenceClusterDatacenter lets datacenter be resolved from a Cluster, which
// only exposes it as a computed attribute (status.atProvider.datacenter).
func referenceClusterDatacenter(r *config.Resource) {
	r.References["datacenter"] = config.Reference{
		TerraformName: "scylladbcloud_cluster",
		Extractor:     `github.com/crossplane/upjet/v2/pkg/resource.ExtractParamPath("datacenter",true)`,
	}
}
