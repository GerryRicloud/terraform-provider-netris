/*
Copyright 2026. RiCloud, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package exists

import (
	"errors"
	"strings"
	"testing"
)

func list(ids ...int) Lister { return func() ([]int, error) { return ids, nil } }

func failing(msg string) Lister { return func() ([]int, error) { return nil, errors.New(msg) } }

func TestSettle(t *testing.T) {
	lookup := errors.New("context deadline exceeded")
	cases := []struct {
		name    string
		listers []Lister
		want    bool
		wantErr string
	}{
		{"listed: still there", []Lister{list(7, 42)}, true, ""},
		{"not listed: gone", []Lister{list(7, 8)}, false, ""},
		{"the listing fails too: unknown, an error", []Lister{failing("busy")}, false, "could not tell whether link 42 still exists"},
		{"second listing has it", []Lister{list(7), list(42)}, true, ""},
		{"first listing fails: an error, not a guess", []Lister{failing("busy"), list(42)}, false, "busy"},
		{"no listing at all: an error, never gone", nil, false, "no listing to ask"},
		{"one listing empty, the other without it: an error", []Lister{list(7, 8), list()}, false, "listing is empty"},
	}
	for _, c := range cases {
		got, err := Settle("link", 42, lookup, c.listers...)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) || !strings.Contains(err.Error(), "deadline") {
				t.Errorf("%s: err = %v, want one naming %q and the lookup's error", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got (%v, %v), want (%v, nil)", c.name, got, err, c.want)
		}
	}
}
