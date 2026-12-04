package clients

import (
	"context"
	"fmt"
	"strings"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
)

// CQLClient logs in to ScyllaDB Cloud clusters over CQL, for the provider shim's CQLClient.
// It opens one short-lived session per call: logins and password changes are rare.
// The driver's 11s timeouts keep an unreachable cluster from blocking a reconcile.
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
func (CQLClient) ChangePassword(ctx context.Context, hosts []string, username, current, desired string) error {
	s, err := cqlSession(hosts, username, current)
	if err != nil {
		return fmt.Errorf("cannot log in with the current password: %w", err)
	}
	defer s.Close()
	if err := s.Query(alterRole(username, desired)).ExecContext(ctx); err != nil {
		return fmt.Errorf("cannot run ALTER ROLE: %w", err)
	}
	return nil
}

// alterRole builds the statement that sets a role's password. The grammar only takes a string literal
// for the password, not a bind marker, so both values are quoted, doubling any quote in them.
func alterRole(username, password string) string {
	return fmt.Sprintf(`ALTER ROLE "%s" WITH PASSWORD = '%s'`,
		strings.ReplaceAll(username, `"`, `""`), strings.ReplaceAll(password, `'`, `''`))
}

func cqlSession(hosts []string, username, password string) (*gocql.Session, error) {
	c := gocql.NewCluster(hosts...)
	c.Authenticator = gocql.PasswordAuthenticator{Username: username, Password: password}
	// Only the given hosts: the peers the nodes report may be private addresses the provider can't reach.
	c.DisableInitialHostLookup = true
	return c.CreateSession()
}
