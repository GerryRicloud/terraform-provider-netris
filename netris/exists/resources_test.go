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

package exists_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/helper/schema"
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/terraform-provider-netris/netris/acl"
	"github.com/netrisai/terraform-provider-netris/netris/acl2"
	"github.com/netrisai/terraform-provider-netris/netris/allocation"
	"github.com/netrisai/terraform-provider-netris/netris/bgp"
	"github.com/netrisai/terraform-provider-netris/netris/bgpobject"
	"github.com/netrisai/terraform-provider-netris/netris/controller"
	"github.com/netrisai/terraform-provider-netris/netris/dhcpoptionset"
	"github.com/netrisai/terraform-provider-netris/netris/inventoryprofile"
	"github.com/netrisai/terraform-provider-netris/netris/l4lb"
	"github.com/netrisai/terraform-provider-netris/netris/lag"
	"github.com/netrisai/terraform-provider-netris/netris/link"
	"github.com/netrisai/terraform-provider-netris/netris/nat"
	"github.com/netrisai/terraform-provider-netris/netris/networkinterface"
	"github.com/netrisai/terraform-provider-netris/netris/pgroup"
	"github.com/netrisai/terraform-provider-netris/netris/port"
	"github.com/netrisai/terraform-provider-netris/netris/portgroup"
	"github.com/netrisai/terraform-provider-netris/netris/roh"
	"github.com/netrisai/terraform-provider-netris/netris/route"
	"github.com/netrisai/terraform-provider-netris/netris/routemap"
	"github.com/netrisai/terraform-provider-netris/netris/server"
	"github.com/netrisai/terraform-provider-netris/netris/servercluster"
	"github.com/netrisai/terraform-provider-netris/netris/serverclustertemplate"
	"github.com/netrisai/terraform-provider-netris/netris/site"
	"github.com/netrisai/terraform-provider-netris/netris/softgate"
	"github.com/netrisai/terraform-provider-netris/netris/subnet"
	"github.com/netrisai/terraform-provider-netris/netris/sw"
	"github.com/netrisai/terraform-provider-netris/netris/tenant"
	"github.com/netrisai/terraform-provider-netris/netris/user"
	"github.com/netrisai/terraform-provider-netris/netris/userrole"
	"github.com/netrisai/terraform-provider-netris/netris/vnet"
	"github.com/netrisai/terraform-provider-netris/netris/vpc"
	"github.com/netrisai/terraform-provider-netris/netris/vpcpeering"
)

const objectID = 42

// controller answers a lookup by ID (GET <base>/42) and the listings of the
// kinds. lookup: busy (500), slow (past the client's timeout), found (the
// object), null (200 with no object), empty (200, an object with no id),
// nullbody (a body of null). A listing: the IDs in lists, as one
// complete page; a path absent from lists answers busy (500).
type fakeController struct {
	lookup    string
	lists     map[string][]int
	slow      time.Duration
	total     int  // meta.totalDocs to report, when above the rows sent
	unsuccess bool // listings answer 200 with isSuccess false
	// rows: full listing rows for a path (a link's with its ends), sent in
	// place of lists' bare IDs.
	rows map[string][]map[string]interface{}
	// listing: how every listing answers, in place of lists and rows:
	// object (200, isSuccess true, data an object, not a list), oneobject
	// (the same, an object with an id), null (a body of null).
	listing string
	// onlyPath: when set, the listing faults (listing, total, unsuccess)
	// apply to this path only; the other listings answer as lists says.
	onlyPath string
	mu       sync.Mutex
	seen     []string // the request URIs, in order
}

func (f *fakeController) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.URL.RequestURI())
	f.mu.Unlock()
	fault := f.onlyPath == "" || r.URL.Path == f.onlyPath
	reply := func(data interface{}, success bool, total int) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": data, "isSuccess": success,
			"meta": map[string]interface{}{"totalDocs": total}})
	}
	if strings.HasSuffix(r.URL.Path, "/42") {
		switch f.lookup {
		case "found":
			reply(map[string]interface{}{"id": objectID}, true, 0)
		case "null":
			reply(nil, true, 0)
		case "empty":
			// An object with no id, isSuccess false: the SDK's GetByID
			// reads isSuccess nowhere and decodes this to an ID-0 object.
			reply(map[string]interface{}{}, false, 0)
		case "nullbody":
			// A body of null: the SDK's lookup dereferences a nil reply.
			_, _ = w.Write([]byte("null"))
		default:
			if f.lookup == "slow" {
				time.Sleep(f.slow)
			}
			http.Error(w, `{"message":"internal error"}`, http.StatusInternalServerError)
		}
		return
	}
	listing := f.listing
	if !fault {
		listing = ""
	}
	switch listing {
	case "object":
		reply(map[string]interface{}{"message": "something went wrong"}, true, 0)
		return
	case "oneobject":
		// One object with an id, not a list of it.
		reply(map[string]interface{}{"id": 5}, true, 0)
		return
	case "null":
		_, _ = w.Write([]byte("null"))
		return
	}
	if rows, ok := f.rows[r.URL.Path]; ok {
		reply(rows, !(f.unsuccess && fault), len(rows))
		return
	}
	ids, ok := f.lists[r.URL.Path]
	if !ok {
		http.Error(w, `{"message":"busy"}`, http.StatusInternalServerError)
		return
	}
	items := []map[string]interface{}{}
	for _, id := range ids {
		items = append(items, map[string]interface{}{"id": id})
	}
	switch r.URL.Path {
	case "/api/v2/ipam/subnets":
		// Subnets under an allocation, as the controller nests them.
		for _, it := range items {
			it["type"] = "subnet"
		}
		items = []map[string]interface{}{{"id": 900, "type": "allocation", "children": items}}
	case "/api/v2/ipam":
		// Allocations, each holding a subnet.
		for i, it := range items {
			it["type"] = "allocation"
			it["children"] = []map[string]interface{}{{"id": 9000 + i, "type": "subnet"}}
		}
	}
	total := len(items)
	if fault && f.total > total {
		total = f.total
	}
	reply(items, !(f.unsuccess && fault), total)
}

type kind struct {
	name     string
	resource func() *schema.Resource
	lists    []string // the listings that decide, in order
	listed   bool     // found by listing alone (no lookup by ID)
}

var kinds = []kind{
	{"link", link.Resource, []string{"/api/v2/link"}, false},
	{"network interface", networkinterface.Resource, []string{"/api/v2/ports"}, false},
	{"port", port.Resource, []string{"/api/v2/ports"}, false},
	{"LAG", lag.Resource, []string{"/api/v2/ports", "/api/v2/ports/aggregatedports"}, false},
	{"server", server.Resource, []string{"/api/v2/hw"}, false},
	{"switch", sw.Resource, []string{"/api/v2/hw"}, false},
	{"softgate", softgate.Resource, []string{"/api/v2/hw"}, false},
	{"controller", controller.Resource, []string{"/api/v2/hw"}, false},
	{"ROH", roh.Resource, []string{"/api/v2/roh"}, false},
	{"NAT", nat.Resource, []string{"/api/v2/nat"}, false},
	{"server cluster", servercluster.Resource, []string{"/api/v2/server-cluster"}, false},
	{"server cluster template", serverclustertemplate.Resource, []string{"/api/v2/server-cluster-template"}, false},
	{"V-Net", vnet.Resource, []string{"/api/v2/vnet"}, false},
	{"VPC peering", vpcpeering.Resource, []string{"/api/v2/vpc-peering"}, false},
	{"L4 load balancer", l4lb.Resource, []string{"/api/v2/l4lb"}, false},
	{"DHCP option set", dhcpoptionset.Resource, []string{"/api/v2/dhcp-option-set"}, false},
	{"VPC", vpc.Resource, []string{"/api/v2/vpc"}, false},
	// Found by listing alone (no lookup by ID).
	{"ACL port group", portgroup.Resource, []string{"/api/aclportgroups"}, true},
	{"route map", routemap.Resource, []string{"/api/ebgproutemaps"}, true},
	{"BGP object", bgpobject.Resource, []string{"/api/ebgpobjects"}, true},
	{"inventory profile", inventoryprofile.Resource, []string{"/api/inventoryProfiles"}, true},
	{"site", site.Resource, []string{"/api/v2/sites"}, true},
	{"tenant", tenant.Resource, []string{"/api/tenants"}, true},
	{"user", user.Resource, []string{"/api/users"}, true},
	{"user role", userrole.Resource, []string{"/api/userroles"}, true},
	{"permission group", pgroup.Resource, []string{"/api/permissiongroups"}, true},
	{"ACL", acl.Resource, []string{"/api/acl"}, true},
	{"ACL 2.0", acl2.Resource, []string{"/api/acltwozero"}, true},
	// Listed filtered by every site: the site listing, then the kind's.
	{"BGP session", bgp.Resource, []string{"/api/sites", "/api/v2/ebgp"}, true},
	{"route", route.Resource, []string{"/api/sites", "/api/routes"}, true},
	// An IPAM tree, by entry type (the fake nests them, see ServeHTTP).
	{"subnet", subnet.Resource, []string{"/api/v2/ipam/subnets"}, true},
	{"allocation", allocation.Resource, []string{"/api/v2/ipam"}, true},
}

// listingOnly: the kinds found by listing alone (no lookup by ID).
func listingOnly(k kind) bool { return k.listed }

func exists(t *testing.T, k kind, f *fakeController, timeout int) (bool, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	defer srv.Close()
	client, err := api.Client(srv.URL, "test", "test", timeout)
	if err != nil {
		t.Fatal(err)
	}
	r := k.resource()
	d := r.TestResourceData()
	d.SetId("42")
	if k.name == "link" {
		// The state's ports, matching no listed row (rows here carry no ends).
		if err := d.Set("ports", []interface{}{"swp1@leaf-01", "swp2@leaf-02"}); err != nil {
			t.Fatal(err)
		}
	}
	return r.Exists(d, client)
}

// A lookup that fails while the listing fails too is not a deletion: the
// check must fail (Terraform then keeps the state), never answer false
// (Terraform would drop it, and the next apply create it again).
func TestALookupAndListingThatFailIsAnErrorNotGone(t *testing.T) {
	for _, k := range kinds {
		got, err := exists(t, k, &fakeController{lookup: "busy", lists: map[string][]int{}}, 5)
		if err == nil || got {
			t.Errorf("%s: got (%v, %v), want an error", k.name, got, err)
		}
	}
}

// What happened in dc2 (2026-12-24): the lookup timed out through a slow
// tunnel, and the link left the state.
func TestATimedOutLookupKeepsTheLink(t *testing.T) {
	f := &fakeController{lookup: "slow", slow: 1500 * time.Millisecond, lists: map[string][]int{}}
	got, err := exists(t, kinds[0], f, 1)
	if err == nil || got || !strings.Contains(err.Error(), "could not tell whether link 42 still exists") {
		t.Errorf("got (%v, %v), want the could-not-tell error", got, err)
	}
	// The listing answering, with the link in it: still there.
	f.lists = map[string][]int{"/api/v2/link": {7, objectID}}
	if got, err := exists(t, kinds[0], f, 1); err != nil || !got {
		t.Errorf("listed after a timed-out lookup: got (%v, %v), want (true, nil)", got, err)
	}
}

// Gone only when every listing answers without the ID.
func TestGoneOnlyWhenTheListingsLackIt(t *testing.T) {
	for _, k := range kinds {
		lists := map[string][]int{}
		for _, p := range k.lists {
			lists[p] = []int{7, 8}
		}
		got, err := exists(t, k, &fakeController{lookup: "busy", lists: lists}, 5)
		if err != nil || got {
			t.Errorf("%s: not listed: got (%v, %v), want (false, nil)", k.name, got, err)
		}
		// Listed by the last listing (a LAG among the aggregated ports).
		lists[k.lists[len(k.lists)-1]] = []int{7, objectID}
		got, err = exists(t, k, &fakeController{lookup: "busy", lists: lists}, 5)
		if err != nil || !got {
			t.Errorf("%s: listed: got (%v, %v), want (true, nil)", k.name, got, err)
		}
	}
}

// A lookup that finds the object: true, without asking the listing (which
// answers busy here).
func TestAFoundLookupIsThere(t *testing.T) {
	for _, k := range kinds {
		if listingOnly(k) {
			continue
		}
		got, err := exists(t, k, &fakeController{lookup: "found", lists: map[string][]int{}}, 5)
		if err != nil || !got {
			t.Errorf("%s: got (%v, %v), want (true, nil)", k.name, got, err)
		}
	}
}

// A lookup answering no object (200, data null): the listing decides, as
// after a failed lookup.
func TestANullLookupAsksTheListing(t *testing.T) {
	for _, k := range kinds {
		if listingOnly(k) {
			continue
		}
		lists := map[string][]int{}
		for _, p := range k.lists {
			lists[p] = []int{7, objectID}
		}
		if got, err := exists(t, k, &fakeController{lookup: "null", lists: lists}, 5); err != nil || !got {
			t.Errorf("%s: listed: got (%v, %v), want (true, nil)", k.name, got, err)
		}
		if got, err := exists(t, k, &fakeController{lookup: "null", lists: map[string][]int{}}, 5); err == nil || got {
			t.Errorf("%s: listing busy: got (%v, %v), want an error", k.name, got, err)
		}
	}
}

// A listing that cannot tell is an error, never "gone": one page of a longer
// collection, a reply that did not succeed, or nothing listed at all.
func TestAListingThatCannotTellIsAnError(t *testing.T) {
	for _, k := range kinds {
		page := map[string][]int{}
		for _, p := range k.lists {
			page[p] = []int{7, 8}
		}
		empty := map[string][]int{}
		for _, p := range k.lists {
			empty[p] = []int{}
		}
		cases := map[string]*fakeController{
			"nothing listed": {lookup: "busy", lists: empty},
		}
		cases["one page of 500"] = &fakeController{lookup: "busy", lists: page, total: 500}
		cases["isSuccess false"] = &fakeController{lookup: "busy", lists: page, unsuccess: true}
		for name, f := range cases {
			if got, err := exists(t, k, f, 5); err == nil || got {
				t.Errorf("%s: %s: got (%v, %v), want an error", k.name, name, got, err)
			}
		}
	}
}

func linkExists(t *testing.T, f *fakeController, ports []interface{}) (bool, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	defer srv.Close()
	client, err := api.Client(srv.URL, "test", "test", 5)
	if err != nil {
		t.Fatal(err)
	}
	r := link.Resource()
	d := r.TestResourceData()
	d.SetId("42")
	if err := d.Set("ports", ports); err != nil {
		t.Fatal(err)
	}
	return r.Exists(d, client)
}

func linkRow(id int, local, remote string) map[string]interface{} {
	return map[string]interface{}{"id": id, "local": map[string]interface{}{"name": local},
		"remote": map[string]interface{}{"name": remote}}
}

// The controller lists a link under its other direction's ID, with its ends
// swapped (dc2, 2026-12-25: none of 47 state IDs listed): after a failed
// lookup the link is still there, found by its two ports.
func TestALinkListedUnderItsOtherDirectionIsThere(t *testing.T) {
	ports := []interface{}{"eth1@dc2-gpu-01", "swp1s0@dc2-leaf-01"}
	f := &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/link": {
		linkRow(7, "swp2s0@dc2-leaf-01", "eth1@dc2-gpu-02"),
		linkRow(64846, "swp1s0@dc2-leaf-01", "eth1@dc2-gpu-01"),
	}}}
	if got, err := linkExists(t, f, ports); err != nil || !got {
		t.Errorf("listed by its ends: got (%v, %v), want (true, nil)", got, err)
	}
	// The same after a lookup that answers no object.
	f.lookup = "null"
	if got, err := linkExists(t, f, ports); err != nil || !got {
		t.Errorf("null lookup, listed by its ends: got (%v, %v), want (true, nil)", got, err)
	}
}

// Gone only when the complete listing has neither its ID nor its two ports;
// one shared port is not the same link.
func TestALinkWhoseEndsAreUnlistedIsGone(t *testing.T) {
	ports := []interface{}{"eth1@dc2-gpu-01", "swp1s0@dc2-leaf-01"}
	f := &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/link": {
		linkRow(7, "swp2s0@dc2-leaf-01", "eth1@dc2-gpu-02"),
		linkRow(8, "swp1s0@dc2-leaf-01", "eth2@dc2-gpu-09"),
	}}}
	if got, err := linkExists(t, f, ports); err != nil || got {
		t.Errorf("not listed: got (%v, %v), want (false, nil)", got, err)
	}
	// An empty listing cannot tell.
	f.rows["/api/v2/link"] = []map[string]interface{}{}
	if got, err := linkExists(t, f, ports); err == nil || got {
		t.Errorf("empty listing: got (%v, %v), want an error", got, err)
	}
}

// A lookup answering an empty object (a 200, data {} with no id, isSuccess
// false: an ID-0 object to the SDK) is no object: the listing decides,
// never "gone" outright, and never "there" outright.
func TestAnEmptyLookupAsksTheListing(t *testing.T) {
	for _, k := range kinds {
		if listingOnly(k) {
			continue
		}
		if got, err := exists(t, k, &fakeController{lookup: "empty", lists: map[string][]int{}}, 5); err == nil || got {
			t.Errorf("%s: empty lookup, listing busy: got (%v, %v), want an error", k.name, got, err)
		}
		lists := map[string][]int{}
		for _, p := range k.lists {
			lists[p] = []int{7, 8}
		}
		if got, err := exists(t, k, &fakeController{lookup: "empty", lists: lists}, 5); err != nil || got {
			t.Errorf("%s: empty lookup, not listed: got (%v, %v), want (false, nil)", k.name, got, err)
		}
		lists[k.lists[len(k.lists)-1]] = []int{7, objectID}
		if got, err := exists(t, k, &fakeController{lookup: "empty", lists: lists}, 5); err != nil || !got {
			t.Errorf("%s: empty lookup, listed: got (%v, %v), want (true, nil)", k.name, got, err)
		}
	}
}

// read runs the resource's Read against the fake controller, the state
// holding ID 42; it returns Read's error and the ID the state holds after.
// A Read that panics (a nil object dereferenced) is reported as a failure of
// that kind, so the others still run.
func read(t *testing.T, k kind, f *fakeController) (id string, err error) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("%s: %s lookup: Read panicked: %v", k.name, f.lookup, p)
			id, err = "42", fmt.Errorf("panicked")
		}
	}()
	srv := httptest.NewServer(f)
	defer srv.Close()
	client, err := api.Client(srv.URL, "test", "test", 5)
	if err != nil {
		t.Fatal(err)
	}
	r := k.resource()
	d := r.TestResourceData()
	d.SetId("42")
	err = r.Read(d, client)
	return d.Id(), err
}

// After Exists found the object listed, a Read whose lookup answers no
// object, or an empty one, must keep the state: never write ID 0 into it nor
// remove it, which the next refresh would take for an object gone. The empty
// reply (no error from the SDK) must fail the Read.
func TestAReadOfNoObjectKeepsTheState(t *testing.T) {
	for _, k := range kinds {
		if listingOnly(k) {
			continue
		}
		for _, mode := range []string{"empty", "null"} {
			id, err := read(t, k, &fakeController{lookup: mode, lists: map[string][]int{}})
			if id != "42" {
				t.Errorf("%s: %s lookup: Read left the state's ID %q, want \"42\"", k.name, mode, id)
			}
			if mode == "empty" && err == nil {
				t.Errorf("%s: empty lookup: Read answered no error, want one", k.name)
			}
		}
	}
}

// A listing whose data is not a list (an object, which the SDK decodes to one
// row with ID 0) or whose body is null cannot tell: an error, never gone, and
// no panic, for every kind (a link checked with its ports too).
func TestAListingThatIsNotAListCannotTell(t *testing.T) {
	for _, k := range kinds {
		for _, mode := range []string{"object", "oneobject", "null"} {
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%s: %s listing: panicked: %v", k.name, mode, p)
					}
				}()
				f := &fakeController{lookup: "busy", listing: mode}
				if got, err := exists(t, k, f, 5); err == nil || got {
					t.Errorf("%s: %s listing: got (%v, %v), want an error", k.name, mode, got, err)
				}
				if k.name == "link" {
					if got, err := linkExists(t, f, []interface{}{"swp1@leaf-01", "swp2@leaf-02"}); err == nil || got {
						t.Errorf("link with ports: %s listing: got (%v, %v), want an error", mode, got, err)
					}
				}
			}()
		}
	}
}

// A LAG is listed in two places (ports, aggregated ports): one of them
// answering empty while the other lists only others cannot tell, never gone;
// listed in either, it is there.
func TestALAGWithOneListingEmptyCannotTell(t *testing.T) {
	var lag kind
	for _, k := range kinds {
		if k.name == "LAG" {
			lag = k
		}
	}
	const ports, aggs = "/api/v2/ports", "/api/v2/ports/aggregatedports"
	for _, l := range []map[string][]int{{ports: {7, 8}, aggs: {}}, {ports: {}, aggs: {7, 8}}} {
		if got, err := exists(t, lag, &fakeController{lookup: "busy", lists: l}, 5); err == nil || got {
			t.Errorf("LAG, %v: got (%v, %v), want an error", l, got, err)
		}
	}
	for _, l := range []map[string][]int{{ports: {objectID}, aggs: {}}, {ports: {}, aggs: {7, objectID}}} {
		if got, err := exists(t, lag, &fakeController{lookup: "busy", lists: l}, 5); err != nil || !got {
			t.Errorf("LAG, %v: got (%v, %v), want (true, nil)", l, got, err)
		}
	}
}

// A link whose state holds no ports (an import, before its first read) and
// whose ID is unlisted cannot tell: the listing may show the other
// direction's ID. Listed by its ID, it is there.
func TestALinkWithNoPortsAndItsIDUnlistedCannotTell(t *testing.T) {
	f := &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{
		"/api/v2/link": {linkRow(7, "swp1@leaf-01", "swp9@leaf-09")}}}
	if got, err := linkExists(t, f, []interface{}{}); err == nil || got {
		t.Errorf("no ports, ID unlisted: got (%v, %v), want an error", got, err)
	}
	f.rows["/api/v2/link"] = append(f.rows["/api/v2/link"], linkRow(objectID, "swp2@leaf-02", "swp3@leaf-03"))
	if got, err := linkExists(t, f, []interface{}{}); err != nil || !got {
		t.Errorf("no ports, ID listed: got (%v, %v), want (true, nil)", got, err)
	}
}

// A lookup whose body is null (the SDK dereferences a nil reply) is an error
// in Exists and in Read, never a crash, and Read keeps the state's ID.
func TestANullBodyLookupIsAnErrorNotACrash(t *testing.T) {
	for _, k := range kinds {
		if listingOnly(k) {
			continue
		}
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%s: null body lookup: Exists panicked: %v", k.name, p)
				}
			}()
			if got, err := exists(t, k, &fakeController{lookup: "nullbody", lists: map[string][]int{}}, 5); err == nil || got {
				t.Errorf("%s: null body lookup: Exists got (%v, %v), want an error", k.name, got, err)
			}
		}()
		id, err := read(t, k, &fakeController{lookup: "nullbody", lists: map[string][]int{}})
		if err == nil || id != "42" {
			t.Errorf("%s: null body lookup: Read got (%q, %v), want an error and ID 42", k.name, id, err)
		}
	}
}

// Importing a link the controller answers with an empty object, or a body of
// null, fails: never an imported ID 0, never a crash.
func TestALinkImportOfNoObjectFails(t *testing.T) {
	for _, mode := range []string{"empty", "nullbody"} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%s lookup: import panicked: %v", mode, p)
				}
			}()
			srv := httptest.NewServer(&fakeController{lookup: mode})
			defer srv.Close()
			client, err := api.Client(srv.URL, "test", "test", 5)
			if err != nil {
				t.Fatal(err)
			}
			r := link.Resource()
			d := r.TestResourceData()
			d.SetId("42")
			out, err := r.Importer.State(d, client)
			if err == nil || len(out) != 0 {
				t.Errorf("%s lookup: import got (%d states, %v), want an error", mode, len(out), err)
			}
		}()
	}
}

// A listing-only kind's Read whose listing answers a body of null (the SDK
// dereferences a nil reply) fails, never crashes, and keeps the state's ID.
func TestAListedKindsReadOfANullListingIsAnError(t *testing.T) {
	for _, k := range kinds {
		if !listingOnly(k) {
			continue
		}
		id, err := read(t, k, &fakeController{lookup: "busy", listing: "null"})
		if err == nil || id != "42" {
			t.Errorf("%s: null listing: Read got (%q, %v), want an error and ID 42", k.name, id, err)
		}
	}
}

// An IPAM entry is found at any depth of the tree, by its type: a subnet
// under an allocation is there; an allocation's ID asked as a subnet is not.
func TestIPAMFindsAnEntryByTypeAtAnyDepth(t *testing.T) {
	var sub, alloc kind
	for _, k := range kinds {
		switch k.name {
		case "subnet":
			sub = k
		case "allocation":
			alloc = k
		}
	}
	if got, err := exists(t, sub, &fakeController{lookup: "busy", lists: map[string][]int{"/api/v2/ipam/subnets": {7, objectID}}}, 5); err != nil || !got {
		t.Errorf("subnet nested under an allocation: got (%v, %v), want (true, nil)", got, err)
	}
	// Subnet 42 under allocation 7: asked as an allocation, 42 is not one.
	tree := []map[string]interface{}{{"id": 7, "type": "allocation",
		"children": []map[string]interface{}{{"id": objectID, "type": "subnet"}}}}
	f := &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/ipam": tree}}
	if got, err := exists(t, alloc, f, 5); err != nil || got {
		t.Errorf("ID 42 a subnet, asked as an allocation: got (%v, %v), want (false, nil)", got, err)
	}
	// The same tree asked for subnets: found, under its allocation.
	f = &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/ipam/subnets": tree}}
	if got, err := exists(t, sub, f, 5); err != nil || !got {
		t.Errorf("subnet 42 under allocation 7: got (%v, %v), want (true, nil)", got, err)
	}
}

// BGP sessions and routes are listed filtered by every site: no site listed
// (as likely the controller answering nothing) cannot tell, even when the
// kind's own listing, then unfiltered, answers without the ID.
func TestBySitesWithNoSiteCannotTell(t *testing.T) {
	for _, k := range kinds {
		if k.name != "BGP session" && k.name != "route" {
			continue
		}
		f := &fakeController{lookup: "busy", lists: map[string][]int{k.lists[0]: {}, k.lists[1]: {7, 8}}}
		if got, err := exists(t, k, f, 5); err == nil || got {
			t.Errorf("%s: no site, the listing without it: got (%v, %v), want an error", k.name, got, err)
		}
	}
}

// The filtered listings ask what the SDK asks: every listed site, and the
// state's VPC when it has one.
func TestFilteredListingsSendTheSDKsFilters(t *testing.T) {
	want := map[string][]string{
		"BGP session": {"/api/sites", "/api/v2/ebgp?filterBySites[]=3&filterBySites[]=5&filterByVpc=9"},
		"route":       {"/api/sites", "/api/routes?filterBySites[]=3&filterBySites[]=5&filterByVpc=9"},
		"subnet":      {"/api/v2/ipam/subnets?filterByVpc=9"},
		"allocation":  {"/api/v2/ipam?filterByVpc=9"},
	}
	for _, k := range kinds {
		w, ok := want[k.name]
		if !ok {
			continue
		}
		lists := map[string][]int{}
		for _, p := range k.lists {
			lists[p] = []int{7}
		}
		lists["/api/sites"] = []int{3, 5}
		f := &fakeController{lookup: "busy", lists: lists}
		srv := httptest.NewServer(f)
		client, err := api.Client(srv.URL, "test", "test", 5)
		if err != nil {
			t.Fatal(err)
		}
		r := k.resource()
		d := r.TestResourceData()
		d.SetId("42")
		if err := d.Set("vpcid", 9); err != nil {
			t.Fatal(err)
		}
		_, _ = r.Exists(d, client)
		// No VPC in the state: the same listing without the VPC filter.
		f2 := &fakeController{lookup: "busy", lists: lists}
		srv2 := httptest.NewServer(f2)
		client2, err := api.Client(srv2.URL, "test", "test", 5)
		if err != nil {
			t.Fatal(err)
		}
		d2 := r.TestResourceData()
		d2.SetId("42")
		_, _ = r.Exists(d2, client2)
		srv.Close()
		srv2.Close()
		asked := func(f *fakeController) []string {
			f.mu.Lock()
			defer f.mu.Unlock()
			out := []string{}
			for _, u := range f.seen {
				if u != "/api/auth" {
					out = append(out, u)
				}
			}
			return out
		}
		if got := asked(f); strings.Join(got, " ") != strings.Join(w, " ") {
			t.Errorf("%s, VPC 9: asked %v, want %v", k.name, got, w)
		}
		w0 := []string{}
		for _, u := range w {
			w0 = append(w0, strings.TrimSuffix(strings.TrimSuffix(u, "?filterByVpc=9"), "filterByVpc=9"))
		}
		if got := asked(f2); strings.Join(got, " ") != strings.Join(w0, " ") {
			t.Errorf("%s, no VPC: asked %v, want %v", k.name, got, w0)
		}
	}
}

// BGP sessions and routes: the sites listed well, the filtered listing
// itself cannot tell (truncated, unsuccessful, not a list, a body of null,
// empty): an error, never gone.
func TestBySitesFilteredListingThatCannotTellIsAnError(t *testing.T) {
	for _, k := range kinds {
		if k.name != "BGP session" && k.name != "route" {
			continue
		}
		lists := map[string][]int{k.lists[0]: {3}, k.lists[1]: {7, 8}}
		cases := map[string]*fakeController{
			"one page of 500": {total: 500},
			"isSuccess false": {unsuccess: true},
			"not a list":      {listing: "object"},
			"one object":      {listing: "oneobject"},
			"a body of null":  {listing: "null"},
		}
		for name, f := range cases {
			f.lookup, f.lists, f.onlyPath = "busy", lists, k.lists[1]
			if got, err := exists(t, k, f, 5); err == nil || got {
				t.Errorf("%s: sites fine, %s: got (%v, %v), want an error", k.name, name, got, err)
			}
		}
		empty := &fakeController{lookup: "busy", lists: map[string][]int{k.lists[0]: {3}, k.lists[1]: {}}}
		if got, err := exists(t, k, empty, 5); err == nil || got {
			t.Errorf("%s: sites fine, filtered listing empty: got (%v, %v), want an error", k.name, got, err)
		}
	}
}

// The controller answers the subnets' listing flat (dc2): found there too.
func TestIPAMFindsASubnetInAFlatListing(t *testing.T) {
	for _, k := range kinds {
		if k.name != "subnet" {
			continue
		}
		flat := []map[string]interface{}{{"id": 7, "type": "subnet"}, {"id": objectID, "type": "subnet"}}
		f := &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/ipam/subnets": flat}}
		if got, err := exists(t, k, f, 5); err != nil || !got {
			t.Errorf("subnet in a flat listing: got (%v, %v), want (true, nil)", got, err)
		}
		f = &fakeController{lookup: "busy", rows: map[string][]map[string]interface{}{"/api/v2/ipam/subnets": flat[:1]}}
		if got, err := exists(t, k, f, 5); err != nil || got {
			t.Errorf("subnet not in a flat listing: got (%v, %v), want (false, nil)", got, err)
		}
	}
}
