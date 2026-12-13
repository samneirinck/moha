package jsonvalue

import (
	"encoding/json"
	"testing"
)

func TestInt(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
		ok   bool
	}{
		{`-7`, -7, true},
		{`"9"`, 9, true},
		{`0`, 0, true},
		{`null`, 0, false},
		{`1.5`, 0, false},
		{`"true"`, 0, false},
	} {
		if got, ok := Int(json.RawMessage(tc.raw)); got != tc.want || ok != tc.ok {
			t.Errorf("Int(%s) = (%d, %t); want (%d, %t)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}
