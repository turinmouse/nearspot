package config

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	c, e := Parse(strings.NewReader("; comment\nidentity_macs = 'AA-BB-CC-DD-EE-FF'\nconfirm_hits=3"))
	if e != nil || !c.HasTargets() || c.ConfirmHits != 3 {
		t.Fatal(c, e)
	}
	for _, v := range []string{"unknown=foo", "irks=00000000000000000000000000000000", "identity_macs=FFFFFFFFFFFF", "backoff_seconds=5,2", "backoff_seconds=", "confirm_hits=0", "debug=maybe", "scanner_uid=1"} {
		if _, e := Parse(strings.NewReader(v)); e == nil {
			t.Fatal(v)
		}
	}
	c, e = Parse(strings.NewReader(""))
	if e != nil || c.ValidateForRun() == nil {
		t.Fatal(c, e)
	}
}
