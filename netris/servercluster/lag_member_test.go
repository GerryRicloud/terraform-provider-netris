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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/terraform"
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/netriswebapi/v2/types/vnet"
)

// lagMember is a V-Net member as the controller lists it.
type lagMember struct {
	ID       int
	Port     string
	Switch   string
	Untagged bool
}

// fakeLagNetris is a server cluster whose frontend V-Net holds members the
// way Netris's dc2 twin lists them (2026-12-13): a port as port@switch, a
// LAG by its ID under a name of both switches. An update takes members by
// ID alone (an existing member, or a LAG it knows) or by port name.
type fakeLagNetris struct {
	sync.Mutex
	t       *testing.T
	created bool
	members []lagMember
	lags    map[int]lagMember // the LAGs the controller has, by ID
	puts    [][]vnet.VNetUpdatePort
}

const lagVNetID = 71

func (f *fakeLagNetris) reply(w http.ResponseWriter, data interface{}) {
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": data, "isSuccess": true})
}

func (f *fakeLagNetris) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	switch {
	case r.Method == "POST" && path == "/api/v2/server-cluster":
		f.created = true
		f.reply(w, map[string]int{"id": fakeClusterID})
	case r.Method == "GET" && path == fmt.Sprintf("/api/v2/server-cluster/%d", fakeClusterID):
		if !f.created {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		f.reply(w, map[string]interface{}{
			"id": fakeClusterID, "name": fakeCluster,
			"admin": map[string]interface{}{"id": 1}, "site": map[string]interface{}{"id": 1},
			"vpc":                map[string]interface{}{"id": 5},
			"srvClusterTemplate": map[string]interface{}{"id": 1},
			"resources":          map[string]interface{}{"vnets": []map[string]interface{}{{"id": lagVNetID, "name": fakeCluster + "-frontend"}}},
		})
	case r.Method == "PUT" && path == fmt.Sprintf("/api/v2/server-cluster/%d", fakeClusterID):
		f.reply(w, nil)
	case r.Method == "DELETE" && path == fmt.Sprintf("/api/v2/server-cluster/%d", fakeClusterID):
		f.created = false
		f.reply(w, nil)
	case r.Method == "GET" && path == fmt.Sprintf("/api/v2/vnet/%d", lagVNetID):
		ports := make([]map[string]interface{}, len(f.members))
		for i, m := range f.members {
			ports[i] = map[string]interface{}{"id": m.ID, "port": m.Port, "switchName": m.Switch,
				"untagged": m.Untagged, "state": map[string]string{"value": "active"}}
		}
		f.reply(w, map[string]interface{}{"id": lagVNetID, "name": fakeCluster + "-frontend",
			"vlan": 0, "ports": ports})
	case r.Method == "GET" && path == "/api/v2/vnet":
		f.reply(w, []map[string]interface{}{{"id": lagVNetID, "name": fakeCluster + "-frontend"}})
	case r.Method == "PUT" && path == fmt.Sprintf("/api/v2/vnet/%d", lagVNetID):
		var u vnet.VNetUpdate
		_ = json.Unmarshal(body, &u)
		f.puts = append(f.puts, u.Ports)
		byID := map[int]lagMember{}
		for _, m := range f.members {
			byID[m.ID] = m
		}
		var next []lagMember
		for _, p := range u.Ports {
			switch {
			case p.ID > 0 && p.Name == "":
				m, ok := byID[p.ID]
				if !ok {
					if m, ok = f.lags[p.ID]; !ok {
						f.t.Errorf("an update names unknown member ID %d", p.ID)
						continue
					}
				}
				m.Untagged = p.Untagged
				next = append(next, m)
			case p.Name != "":
				parts := strings.SplitN(p.Name, "@", 2)
				next = append(next, lagMember{ID: 900 + len(next), Port: parts[0], Switch: parts[1], Untagged: p.Untagged})
			default:
				f.t.Errorf("an update member with neither ID nor name: %+v", p)
			}
		}
		f.members = next
		f.reply(w, nil)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, path)
		http.Error(w, "unexpected", http.StatusNotFound)
	}
}

func (f *fakeLagNetris) listing() string {
	f.Lock()
	defer f.Unlock()
	var out []string
	for _, m := range f.members {
		out = append(out, fmt.Sprintf("%d:%s:%t", m.ID, m.Port, m.Untagged))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func lagMemberConfig(member string) string {
	return `
resource "netris_servercluster" "mgmt" {
  name       = "` + fakeCluster + `"
  adminid    = 1
  siteid     = 1
  vpcid      = 5
  templateid = 1
` + member + `}
`
}

// A server cluster binds a management server's LAG by lag_id (tagged, then
// untagged), then drops it; a member programmed by membership (agg30) stays
// throughout, and every write names existing members by ID alone. Each
// step's second plan is empty (the SDK harness checks it): the LAG reads
// back by its ID although the controller lists it under a name of both
// switches.
func TestServerClusterLagMember(t *testing.T) {
	agg14 := lagMember{ID: 5190, Port: "agg14[swp14s0@dc2-leaf-01, swp14s0@dc2-leaf-02]", Switch: "dc2-leaf-01, dc2-leaf-02"}
	fake := &fakeLagNetris{t: t,
		members: []lagMember{{ID: 6000, Port: "agg30[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]", Switch: "dc2-leaf-01, dc2-leaf-02", Untagged: true}},
		lags:    map[int]lagMember{5190: agg14},
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	provider := &schema.Provider{
		ResourcesMap: map[string]*schema.Resource{"netris_servercluster": Resource()},
		ConfigureFunc: func(*schema.ResourceData) (interface{}, error) {
			return api.Client(srv.URL, "test", "test", 5)
		},
	}

	want := func(listing string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := fake.listing(); got != listing {
				return fmt.Errorf("V-Net members %q, want %q", got, listing)
			}
			for _, put := range fake.puts {
				for _, p := range put {
					if p.ID > 0 && p.Name != "" {
						return fmt.Errorf("a member sent with both ID and name: %+v", p)
					}
				}
			}
			return nil
		}
	}
	lag := func(untagged string) string {
		return `  vnet_ports {
    postfix  = "frontend"
    lag_id   = 5190
    untagged = ` + untagged + `
  }
`
	}

	resource.UnitTest(t, resource.TestCase{
		Providers: map[string]terraform.ResourceProvider{"netris": provider},
		Steps: []resource.TestStep{
			{
				Config: lagMemberConfig(lag("false")),
				Check: resource.ComposeTestCheckFunc(
					want("5190:agg14[swp14s0@dc2-leaf-01, swp14s0@dc2-leaf-02]:false,6000:agg30[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]:true"),
					resource.TestCheckResourceAttr("netris_servercluster.mgmt", "vnet_ports.#", "1"),
				),
			},
			{
				Config: lagMemberConfig(lag("true")),
				Check:  want("5190:agg14[swp14s0@dc2-leaf-01, swp14s0@dc2-leaf-02]:true,6000:agg30[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]:true"),
			},
			{
				Config: lagMemberConfig(""),
				Check:  want("6000:agg30[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]:true"),
			},
		},
	})
}

// netris_vnet_ports binds an uncommissioned server's LAG to the parking
// V-Net by lag_id (the MC-LAG parking binding), then lets it go on destroy;
// the member programmed by membership (agg30) stays. Each step's second
// plan is empty.
func TestVNetPortsLagMember(t *testing.T) {
	agg29 := lagMember{ID: 5205, Port: "agg29[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]", Switch: "dc2-leaf-01, dc2-leaf-02"}
	fake := &fakeLagNetris{t: t,
		members: []lagMember{{ID: 6000, Port: "agg30[swp5s0@dc2-leaf-01, swp5s0@dc2-leaf-02]", Switch: "dc2-leaf-01, dc2-leaf-02", Untagged: true}},
		lags:    map[int]lagMember{5205: agg29},
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	provider := &schema.Provider{
		ResourcesMap: map[string]*schema.Resource{"netris_vnet_ports": ResourceVNetPorts()},
		ConfigureFunc: func(*schema.ResourceData) (interface{}, error) {
			return api.Client(srv.URL, "test", "test", 5)
		},
	}

	resource.UnitTest(t, resource.TestCase{
		Providers: map[string]terraform.ResourceProvider{"netris": provider},
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "netris_vnet_ports" "parking" {
  vnet_id = %d
  ports {
    lag_id   = 5205
    untagged = true
  }
}
`, lagVNetID),
				Check: func(*terraform.State) error {
					if got, want := fake.listing(), "5205:agg29[swp4s0@dc2-leaf-01, swp4s0@dc2-leaf-02]:true,6000:agg30[swp5s0@dc2-leaf-01, swp5s0@dc2-leaf-02]:true"; got != want {
						return fmt.Errorf("V-Net members %q, want %q", got, want)
					}
					return nil
				},
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if got, want := fake.listing(), "6000:agg30[swp5s0@dc2-leaf-01, swp5s0@dc2-leaf-02]:true"; got != want {
				return fmt.Errorf("after destroy, V-Net members %q, want %q", got, want)
			}
			return nil
		},
	})
}
