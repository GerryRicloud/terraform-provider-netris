package networkinterface

import "testing"

// A LAG member is listed as "swp13s0[in: agg3]"; its name is swp13s0.
func TestPortNameDropsLAGAnnotation(t *testing.T) {
	for in, want := range map[string]string{
		"swp13s0":            "swp13s0",
		"swp13s0[in: agg3]":  "swp13s0",
		"swp13s0 [in: agg3]": "swp13s0",
		"swp1":               "swp1",
	} {
		if got := portName(in); got != want {
			t.Errorf("portName(%q) = %q, want %q", in, got, want)
		}
	}
}
