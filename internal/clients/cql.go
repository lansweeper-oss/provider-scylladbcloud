package clients

import (
	"context"
	"fmt"
	"strings"
	"time"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
)

// cqlTimeout bounds every connection and query, so an unreachable cluster fails a reconcile
// instead of blocking it.
const cqlTimeout = 10 * time.Second

// CQLClient logs in to ScyllaDB Cloud clusters over CQL, for the provider shim's CQLClient.
// It opens one short-lived session per call: logins and password changes are rare.
// shortcut: plain CQL on port 9042, like the connection secret; clusters that only accept TLS need 9142 and the CA.
type CQLClient struct{}

// Login returns nil if password logs in as username.
func (CQLClient) Login(_ context.Context, hosts []string, username, password string) error {
	s, err := cqlSession(hosts, username, password)
	if err != nil {
		return err
	}
	s.Close()
	return nil
}

// ChangePassword logs in with the current password and sets the desired one with ALTER ROLE.
// Role statements don't take bind markers, so the values are quoted instead.
func (CQLClient) ChangePassword(ctx context.Context, hosts []string, username, current, desired string) error {
	s, err := cqlSession(hosts, username, current)
	if err != nil {
		return fmt.Errorf("cannot log in with the current password: %w", err)
	}
	defer s.Close()
	stmt := fmt.Sprintf("ALTER ROLE %s WITH PASSWORD = %s", quoteIdentifier(username), quoteLiteral(desired))
	if err := s.Query(stmt).ExecContext(ctx); err != nil {
		return fmt.Errorf("cannot run ALTER ROLE: %w", err)
	}
	return nil
}

func cqlSession(hosts []string, username, password string) (*gocql.Session, error) {
	c := gocql.NewCluster(hosts...)
	c.Authenticator = gocql.PasswordAuthenticator{Username: username, Password: password}
	c.ConnectTimeout = cqlTimeout
	c.Timeout = cqlTimeout
	// Only the given hosts: the peers the nodes report may be private addresses the provider can't reach.
	c.DisableInitialHostLookup = true
	c.Consistency = gocql.Quorum
	// The driver takes no context to connect; ConnectTimeout bounds it instead.
	return c.CreateSession()
}

// quoteIdentifier quotes a CQL identifier, doubling any double quote in it.
func quoteIdentifier(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// quoteLiteral quotes a CQL string literal, doubling any single quote in it.
func quoteLiteral(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `''`) + `'`
}
