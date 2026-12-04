package clients

import "testing"

// The password comes from a user's secret and ends up inside a CQL statement.
func TestCQLQuoting(t *testing.T) {
	if got, want := quoteLiteral(`it's'; DROP ROLE x; --`), `'it''s''; DROP ROLE x; --'`; got != want {
		t.Errorf("literal: want %s, got %s", want, got)
	}
	if got, want := quoteIdentifier(`sc"ylla`), `"sc""ylla"`; got != want {
		t.Errorf("identifier: want %s, got %s", want, got)
	}
}
