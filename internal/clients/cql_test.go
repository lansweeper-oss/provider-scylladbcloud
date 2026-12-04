package clients

import "testing"

// The password comes from a user's secret and ends up inside a CQL statement.
func TestAlterRole(t *testing.T) {
	got := alterRole(`sc"ylla`, `it's'; DROP ROLE x; --`)
	if want := `ALTER ROLE "sc""ylla" WITH PASSWORD = 'it''s''; DROP ROLE x; --'`; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
}
