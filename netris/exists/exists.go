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

// Package exists settles a resource's existence check when looking the
// object up by its ID failed, or found nothing.
//
// A failed lookup alone does not mean the object is gone: the controller
// may be slow (a timeout), unreachable or erring, and the SDK reports a
// missing object and a failed request alike, as an error, as no object, or
// as an object without an ID (its lookups read no isSuccess: a reply with
// data {} decodes to ID 0). Resources treat the last two the same.
// Terraform drops from its state a resource whose Exists returns false, and
// the next apply creates it again; the controller then refuses it (a port
// already in use) or makes a second one. So the controller's listing of
// that kind decides: the object is gone only when a complete listing
// answers without its ID. A listing that fails, says it did not succeed,
// is incomplete (fewer rows than its total), answers data that is not a list
// (an object, which the SDK would decode as a list of it), holds a row
// without an ID or is empty (data [] or null) cannot tell: the check fails, and the
// state stays as it is.
package exists

import (
	"fmt"

	"github.com/netrisai/netriswebapi/http"
	api "github.com/netrisai/netriswebapi/v2"
)

// Lister returns the IDs the controller lists for one kind of object.
type Lister func() ([]int, error)

// Settle answers Exists for kind/id after lookupErr (nil when the lookup
// found no object): true if a listing has the ID, false if every listing
// answers without it, an error if one fails or any is empty (a kind listed
// in two places, as a LAG, is not gone because one of them answered empty).
func Settle(kind string, id int, lookupErr error, listers ...Lister) (bool, error) {
	cannotTell := func(why string) error {
		if lookupErr == nil {
			return fmt.Errorf("could not tell whether %s %d still exists: %s", kind, id, why)
		}
		return fmt.Errorf("could not tell whether %s %d still exists: looking it up: %v; %s", kind, id, lookupErr, why)
	}
	if len(listers) == 0 {
		return false, cannotTell("no listing to ask")
	}
	empty := false
	for _, list := range listers {
		ids, err := list()
		if err != nil {
			return false, cannotTell("listing: " + err.Error())
		}
		if len(ids) == 0 {
			empty = true
		}
		for _, i := range ids {
			if i == id {
				return true, nil
			}
		}
	}
	if empty {
		// A listing empty: as likely a controller answering nothing as a
		// kind whose last object went. If it did go, remove it from the
		// state by hand (terraform state rm).
		return false, cannotTell("its listing is empty (if it was the last of its kind and is gone, " +
			"remove it from the state: terraform state rm)")
	}
	return false, nil
}

// Listed answers Exists for a kind the provider finds by listing alone.
func Listed(kind string, id int, listers ...Lister) (bool, error) {
	return Settle(kind, id, nil, listers...)
}

// Recovered, deferred in an existence check, turns a panic into the check's
// error: the SDK dereferences a nil reply (a body of null) inside its lookups.
func Recovered(kind, id string, ok *bool, err *error) {
	if p := recover(); p != nil {
		*ok, *err = false, fmt.Errorf("could not tell whether %s %s still exists: the lookup failed: %v", kind, id, p)
	}
}

// ReadRecovered, deferred in a Read (or an import), turns a panic in the
// SDK's lookup into its error; the state is not touched before the lookup.
func ReadRecovered(kind, id string, err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("reading %s %s: the lookup failed: %v; the state is kept as it was (run again)", kind, id, p)
	}
}

// NotRead is a Read's error when the lookup by ID answered with no object,
// or one without an ID (an empty reply, as the controller sends when it
// errs). Read fails and keeps the state, rather than writing ID 0 into it or
// removing it, which the next refresh would take for an object gone. In a
// refresh Exists answered first (by the lookup or a listing); after a Create
// the resource is then tainted, kept in the state, not lost.
func NotRead(kind, id string) error {
	return fmt.Errorf("reading %s %s: the controller answered with no object; the state is kept as it was (run again)", kind, id)
}

// v2 lists a v2 collection by its path, reading the reply's envelope: a
// reply that does not succeed (isSuccess false), or holds fewer rows than
// its meta.totalDocs (a page of it), is an error, never a short list. Not
// every collection reports totalDocs (dc2, 2026-12-25: link, ports and hw
// do, counting the rows sent; ports/aggregatedports, server-cluster and
// vnet do not; the others were not looked at), and where it is missing the
// check cannot see a truncated page; the SDK lists these collections with
// no paging, and the provider already takes such a listing as complete.
func v2(c *api.Clientset, path string) Lister {
	return func() ([]int, error) {
		reply, err := fetch(c, path)
		if err != nil {
			return nil, err
		}
		var rows []struct {
			ID int `json:"id"`
		}
		if err := http.Decode(reply.Data, &rows); err != nil {
			return nil, fmt.Errorf("%s: %v", path, err)
		}
		if reply.Meta.TotalDocs > len(rows) {
			return nil, fmt.Errorf("%s: an incomplete listing, %d of %d", path, len(rows), reply.Meta.TotalDocs)
		}
		ids := make([]int, 0, len(rows))
		for _, r := range rows {
			if r.ID <= 0 {
				return nil, noID(path)
			}
			ids = append(ids, r.ID)
		}
		return ids, nil
	}
}

// fetch reads a listing's reply and its envelope: an error, a nil reply (a
// body of null), isSuccess false or data that is not a list is an error.
func fetch(c *api.Clientset, path string) (*http.APIResponse, error) {
	reply, err := c.Client.Get(c.Client.URL.String() + path)
	if err != nil {
		return nil, err
	}
	if reply == nil {
		return nil, fmt.Errorf("%s: the controller answered nothing", path)
	}
	if !reply.IsSuccess {
		return nil, fmt.Errorf("%s: the controller did not succeed: %s", path, reply.Message)
	}
	if err := isList(path, reply.Data); err != nil {
		return nil, err
	}
	return reply, nil
}

// LinkEnds answers Exists for a link after lookupErr (nil when the lookup
// found no object). The controller keeps a link as two records, one per
// direction, each with its own ID, and lists only one of them: the ID a
// state holds may be the unlisted one (dc2, 2026-12-25: none of 47 state
// IDs listed). So a listed row counts as this link when it has the ID or
// joins the same two ports, in either order. With no ports known (an import,
// before its first read), an unlisted ID cannot tell: the listing may show
// the other direction's ID. Like Settle, a listing that fails, is incomplete
// or is empty cannot tell: an error, and the state stays. A link deleted and
// made again on the same two ports (a new ID) matches by its ports: Exists
// answers true and Read then fails on the old ID, every run, until the old
// one is removed from the state (terraform state rm); never a second create.
func LinkEnds(id int, ports []string, lookupErr error, c *api.Clientset) (bool, error) {
	cannotTell := func(why string) error {
		if lookupErr == nil {
			return fmt.Errorf("could not tell whether link %d still exists: %s", id, why)
		}
		return fmt.Errorf("could not tell whether link %d still exists: looking it up: %v; %s", id, lookupErr, why)
	}
	rows, err := linkRows(c)
	if err != nil {
		return false, cannotTell("listing: " + err.Error())
	}
	if len(rows) == 0 {
		return false, cannotTell("its listing is empty (if it was the last link and is gone, " +
			"remove it from the state: terraform state rm)")
	}
	for _, r := range rows {
		if r.ID == id {
			return true, nil
		}
		if len(ports) == 2 && ((r.Local.Name == ports[0] && r.Remote.Name == ports[1]) ||
			(r.Local.Name == ports[1] && r.Remote.Name == ports[0])) {
			return true, nil
		}
	}
	if len(ports) != 2 {
		return false, cannotTell("its ID is not listed and the state holds no ports to match it by " +
			"(the listing may show the other direction's ID)")
	}
	return false, nil
}

type linkRow struct {
	ID    int `json:"id"`
	Local struct {
		Name string `json:"name"`
	} `json:"local"`
	Remote struct {
		Name string `json:"name"`
	} `json:"remote"`
}

// linkRows reads the link listing's rows (ID and both ends), held to the
// same envelope checks as v2's.
func linkRows(c *api.Clientset) ([]linkRow, error) {
	const path = "/api/v2/link"
	reply, err := fetch(c, path)
	if err != nil {
		return nil, err
	}
	var rows []linkRow
	if err := http.Decode(reply.Data, &rows); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if reply.Meta.TotalDocs > len(rows) {
		return nil, fmt.Errorf("%s: an incomplete listing, %d of %d", path, len(rows), reply.Meta.TotalDocs)
	}
	for _, r := range rows {
		if r.ID <= 0 {
			return nil, noID(path)
		}
	}
	return rows, nil
}

// isList: a listing's data must be a list (or none, an empty listing). The
// SDK's decoding is loose: data that is one object comes back as a list of
// that one object, which would read as a listing without the ID asked for.
func isList(what string, data interface{}) error {
	switch data.(type) {
	case nil, []interface{}:
		return nil
	}
	return fmt.Errorf("%s: the reply's data is not a list (%T)", what, data)
}

// noID: a listed row without an ID (a list of objects, one of them without
// an id); counted as a row, it would make an empty listing look like
// one that answered without the ID. It is an error, never a short list.
func noID(what string) error {
	return fmt.Errorf("%s: a listed row without an id (the reply's data is not a list of objects)", what)
}

// The v2 collections.
func Links(c *api.Clientset) Lister           { return v2(c, "/api/v2/link") }
func Ports(c *api.Clientset) Lister           { return v2(c, "/api/v2/ports") }
func AggregatedPorts(c *api.Clientset) Lister { return v2(c, "/api/v2/ports/aggregatedports") }

// Inventory lists switches, servers, softgates and controllers, without
// their health (lighter, as the SDK's GetSkipHealth).
func Inventory(c *api.Clientset) Lister              { return v2(c, "/api/v2/hw?showHealth=false") }
func ROHs(c *api.Clientset) Lister                   { return v2(c, "/api/v2/roh") }
func NATs(c *api.Clientset) Lister                   { return v2(c, "/api/v2/nat") }
func ServerClusters(c *api.Clientset) Lister         { return v2(c, "/api/v2/server-cluster") }
func ServerClusterTemplates(c *api.Clientset) Lister { return v2(c, "/api/v2/server-cluster-template") }
func VNets(c *api.Clientset) Lister                  { return v2(c, "/api/v2/vnet") }
func VPCPeerings(c *api.Clientset) Lister            { return v2(c, "/api/v2/vpc-peering") }
func L4LBs(c *api.Clientset) Lister                  { return v2(c, "/api/v2/l4lb") }
func DHCPOptionSets(c *api.Clientset) Lister         { return v2(c, "/api/v2/dhcp-option-set") }

// The v1 kinds, read as the v2 ones (their replies carry the same envelope:
// isSuccess, data, and no meta.totalDocs), not through the SDK, whose loose
// decoding takes data that is one object for a list of it.
func PortGroups(c *api.Clientset) Lister        { return v2(c, "/api/aclportgroups") }
func RouteMaps(c *api.Clientset) Lister         { return v2(c, "/api/ebgproutemaps") }
func BGPObjects(c *api.Clientset) Lister        { return v2(c, "/api/ebgpobjects") }
func InventoryProfiles(c *api.Clientset) Lister { return v2(c, "/api/inventoryProfiles") }

// The kinds the provider finds by listing alone, at the SDK's addresses.
func Sites(c *api.Clientset) Lister            { return v2(c, "/api/v2/sites") }
func Tenants(c *api.Clientset) Lister          { return v2(c, "/api/tenants") }
func Users(c *api.Clientset) Lister            { return v2(c, "/api/users") }
func UserRoles(c *api.Clientset) Lister        { return v2(c, "/api/userroles") }
func PermissionGroups(c *api.Clientset) Lister { return v2(c, "/api/permissiongroups") }
func ACLs(c *api.Clientset) Lister             { return v2(c, "/api/acl") }
func ACL2s(c *api.Clientset) Lister            { return v2(c, "/api/acltwozero") }
func VPCs(c *api.Clientset) Lister             { return v2(c, "/api/v2/vpc") }

// BGPs lists the BGP sessions as the SDK does: filtered by every site (the
// v1 site listing, as the SDK's v2 BGP client reads it) and, with vpc above
// 0, by that VPC.
func BGPs(c *api.Clientset, vpc int) Lister {
	return bySites(c, "/api/sites", "/api/v2/ebgp", vpc)
}

// Routes lists the static routes as the SDK does: filtered by every site
// (the v1 site listing) and, with vpc above 0, by that VPC.
func Routes(c *api.Clientset, vpc int) Lister {
	return bySites(c, "/api/sites", "/api/routes", vpc)
}

func bySites(c *api.Clientset, sitesPath, path string, vpc int) Lister {
	return func() ([]int, error) {
		sites, err := v2(c, sitesPath)()
		if err != nil {
			return nil, err
		}
		if len(sites) == 0 {
			return nil, fmt.Errorf("%s: no sites listed, so no listing to filter by them", sitesPath)
		}
		q := ""
		for _, s := range sites {
			q += fmt.Sprintf("filterBySites[]=%d&", s)
		}
		if vpc > 0 {
			q += fmt.Sprintf("filterByVpc=%d", vpc)
		}
		return v2(c, path+"?"+q)()
	}
}

type ipamRow struct {
	ID       int       `json:"id"`
	Type     string    `json:"type"`
	Children []ipamRow `json:"children"`
}

// IPAM lists the IDs of the IPAM entries of one type (allocation, subnet),
// at every depth of the tree the controller answers (subnets sit under
// allocations), with vpc above 0 filtered by that VPC as the SDK does. Any
// entry without an ID is an error, as in v2.
func IPAM(c *api.Clientset, path, typ string, vpc int) Lister {
	if vpc > 0 {
		path += fmt.Sprintf("?filterByVpc=%d", vpc)
	}
	return func() ([]int, error) {
		reply, err := fetch(c, path)
		if err != nil {
			return nil, err
		}
		var rows []ipamRow
		if err := http.Decode(reply.Data, &rows); err != nil {
			return nil, fmt.Errorf("%s: %v", path, err)
		}
		if reply.Meta.TotalDocs > len(rows) {
			return nil, fmt.Errorf("%s: an incomplete listing, %d of %d", path, len(rows), reply.Meta.TotalDocs)
		}
		ids := []int{}
		var walk func([]ipamRow) error
		walk = func(rs []ipamRow) error {
			for _, r := range rs {
				if r.ID <= 0 {
					return noID(path)
				}
				if r.Type == typ {
					ids = append(ids, r.ID)
				}
				if err := walk(r.Children); err != nil {
					return err
				}
			}
			return nil
		}
		if err := walk(rows); err != nil {
			return nil, err
		}
		return ids, nil
	}
}
