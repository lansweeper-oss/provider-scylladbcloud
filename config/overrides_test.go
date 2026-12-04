package config

import (
	"reflect"
	"testing"
)

func TestCQLConnectionDetails(t *testing.T) {
	tests := map[string]struct {
		attr map[string]any
		want map[string][]byte
	}{
		"publishes every key": {
			attr: map[string]any{
				"cql_username":   "scylla",
				"cql_password":   "secret",
				"ca_certificate": "PEM",
				"node_dns_names": []any{"node-0.example", "", "node-1.example"},
				"datacenter":     "AWS_US_EAST_1",
				"name":           "my-cluster",
			},
			want: map[string][]byte{
				"username":         []byte("scylla"),
				"password":         []byte("secret"),
				"ca.crt":           []byte("PEM"),
				"seeds":            []byte("node-0.example,node-1.example"),
				"datacenter":       []byte("AWS_US_EAST_1"),
				"clusterName":      []byte("my-cluster"),
				"connectionString": []byte("cassandra://scylla:secret@node-0.example:9042,node-1.example:9042"),
			},
		},
		"percent-encodes the connection string credentials": {
			attr: map[string]any{
				"cql_username":   "scylla",
				"cql_password":   "p@ss:w/rd, +x",
				"node_dns_names": []any{"node-0.example"},
			},
			want: map[string][]byte{
				"username":         []byte("scylla"),
				"password":         []byte("p@ss:w/rd, +x"),
				"seeds":            []byte("node-0.example"),
				"connectionString": []byte("cassandra://scylla:p%40ss%3Aw%2Frd%2C%20%2Bx@node-0.example:9042"),
			},
		},
		"skips empty and missing values": {
			attr: map[string]any{"cql_username": "scylla", "cql_password": "", "node_dns_names": []any{""}},
			want: map[string][]byte{"username": []byte("scylla")},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := cqlConnectionDetails(tt.attr)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("want %q, got %q (error %v)", tt.want, got, err)
			}
		})
	}
}
