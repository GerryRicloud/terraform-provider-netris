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

package servercluster

import (
	"testing"

	"github.com/netrisai/netriswebapi/v2/types/vnet"
)

func detailPort(id int, port, sw string) vnet.VNetDetailedPort {
	p := vnet.VNetDetailedPort{ID: id, Port: port, SwitchName: sw, Untagged: true}
	p.State.Value = "active"
	return p
}

func TestPortEntry(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]interface{}
		want staticPort
		err  bool
	}{
		{"port", map[string]interface{}{"port": "swp1@leaf-01", "lag_id": 0, "untagged": true}, staticPort{Name: "swp1@leaf-01", Untagged: true}, false},
		{"lag", map[string]interface{}{"port": "", "lag_id": 23, "untagged": true}, staticPort{LagID: 23, Untagged: true}, false},
		{"both", map[string]interface{}{"port": "swp1@leaf-01", "lag_id": 23, "untagged": true}, staticPort{}, true},
		{"neither", map[string]interface{}{"port": "", "lag_id": 0, "untagged": true}, staticPort{}, true},
		{"negative lag", map[string]interface{}{"port": "", "lag_id": -1, "untagged": true}, staticPort{}, true},
	}
	for _, c := range cases {
		got, err := portEntry(c.in)
		if (err != nil) != c.err {
			t.Errorf("%s: err = %v, want error %v", c.name, err, c.err)
			continue
		}
		if !c.err && got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestGroupPortsDeduplicatesByMember(t *testing.T) {
	got, err := groupPorts([]interface{}{
		map[string]interface{}{"port": "", "lag_id": 23, "untagged": false},
		map[string]interface{}{"port": "", "lag_id": 23, "untagged": true},
		map[string]interface{}{"port": "swp2@leaf-01", "lag_id": 0, "untagged": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (staticPort{LagID: 23, Untagged: true}) || got[1].Name != "swp2@leaf-01" {
		t.Errorf("got %+v", got)
	}
	if _, err := groupPorts([]interface{}{map[string]interface{}{"port": "", "lag_id": 0, "untagged": true}}); err == nil {
		t.Error("an entry with neither port nor lag_id must be refused")
	}
}

// A LAG is added by ID with no name; other members (a cluster-programmed
// port, another configuration's LAG) stay untouched.
func TestMergePortListAddsALagByID(t *testing.T) {
	existing := []vnet.VNetDetailedPort{detailPort(5, "swp9", "leaf-01"), detailPort(40, "agg2", "leaf-01")}
	got, dropped := mergePortList(existing, 102, []staticPort{{LagID: 23, Untagged: true}}, nil)
	if dropped != 0 || len(got) != 3 {
		t.Fatalf("got %d members, %d dropped: %+v", len(got), dropped, got)
	}
	add := got[2]
	if add.ID != 23 || add.Name != "" || !add.Untagged || !add.AccessMode || add.Vlan != "102" || add.State != "active" {
		t.Errorf("added LAG member = %+v", add)
	}
	if got[0].ID != 5 || got[0].Name != "" || got[1].ID != 40 || got[1].Name != "" {
		t.Errorf("existing members go back by ID alone: %+v", got[:2])
	}
}

// A LAG already on the V-Net is refreshed in place, matched by its ID,
// not added twice.
func TestMergePortListRefreshesAnExistingLag(t *testing.T) {
	existing := []vnet.VNetDetailedPort{detailPort(23, "agg13", "leaf-01")}
	existing[0].Untagged = false
	got, _ := mergePortList(existing, 0, []staticPort{{LagID: 23, Untagged: true}}, nil)
	if len(got) != 1 || got[0].ID != 23 || !got[0].Untagged || !got[0].AccessMode {
		t.Errorf("got %+v", got)
	}
}

// A LAG no longer declared is dropped by its ID; a port no longer declared
// by its name; the rest stay.
func TestMergePortListDropsUndeclaredMembers(t *testing.T) {
	existing := []vnet.VNetDetailedPort{
		detailPort(23, "agg13", "leaf-01"),
		detailPort(7, "swp3", "leaf-02"),
		detailPort(8, "swp4", "leaf-02"),
	}
	old := []staticPort{{LagID: 23, Untagged: true}, {Name: "swp3@leaf-02", Untagged: true}}
	got, dropped := mergePortList(existing, 0, nil, old)
	if dropped != 2 || len(got) != 1 || got[0].ID != 8 {
		t.Errorf("got %+v, %d dropped", got, dropped)
	}
}

// Switching a server from its two ports (EVPN-MH) to its LAG (MC-LAG) in
// one update drops the ports and adds the LAG.
func TestMergePortListSwapsPortsForALag(t *testing.T) {
	existing := []vnet.VNetDetailedPort{detailPort(7, "swp3", "leaf-01"), detailPort(8, "swp3", "leaf-02")}
	old := []staticPort{{Name: "swp3@leaf-01", Untagged: true}, {Name: "swp3@leaf-02", Untagged: true}}
	got, dropped := mergePortList(existing, 0, []staticPort{{LagID: 23, Untagged: true}}, old)
	if dropped != 2 || len(got) != 1 || got[0].ID != 23 {
		t.Errorf("got %+v, %d dropped", got, dropped)
	}
}

// Ports keep working as before: by name, untagged with the V-Net's vlan.
func TestMergePortListPortsByName(t *testing.T) {
	got, _ := mergePortList(nil, 5, []staticPort{{Name: "swp1@leaf-01", Untagged: true}, {Name: "swp1@leaf-02", Untagged: false}}, nil)
	if len(got) != 2 || got[0].Name != "swp1@leaf-01" || got[0].ID != 0 || got[0].Vlan != "5" || got[1].Vlan != "" || got[1].Untagged {
		t.Errorf("got %+v", got)
	}
}

// A LAG as the controller lists it (Netris's dc2 twin): its name names both
// switches; matched by its ID, and sent back by its ID alone.
func TestMergePortListTwinLagListing(t *testing.T) {
	existing := []vnet.VNetDetailedPort{detailPort(5190, "agg14[swp14s0@dc2-leaf-01, swp14s0@dc2-leaf-02]", "dc2-leaf-01, dc2-leaf-02")}
	existing[0].Untagged = false
	got, dropped := mergePortList(existing, 0, []staticPort{{LagID: 5190, Untagged: false}}, nil)
	if dropped != 0 || len(got) != 1 || got[0].ID != 5190 || got[0].Name != "" || got[0].Untagged {
		t.Errorf("got %+v", got)
	}
	got, dropped = mergePortList(existing, 0, nil, []staticPort{{LagID: 5190}})
	if dropped != 1 || len(got) != 0 {
		t.Errorf("unbinding the LAG: got %+v, %d dropped", got, dropped)
	}
}
