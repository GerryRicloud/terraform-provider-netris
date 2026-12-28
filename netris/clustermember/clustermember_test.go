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

package clustermember

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/terraform"
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/terraform-provider-netris/netris/internal/fakenetris"
	"github.com/netrisai/terraform-provider-netris/netris/membership"
)

const parking, tenant = 3, 7

func setup(t *testing.T, c *fakenetris.Controller) *api.Clientset {
	t.Helper()
	settle := membership.Settle
	membership.Settle = 0
	t.Cleanup(func() { membership.Settle = settle })
	client := c.Start(t)
	membership.Warm(client) // as providerConfigure does
	return client
}

func member(t *testing.T, cluster, server int) *schema.ResourceData {
	return schema.TestResourceDataRaw(t, Resource().Schema, map[string]interface{}{"cluster_id": cluster, "server_id": server})
}

func TestCreateParksAServerInNoCluster(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {26}, tenant: {}}, Servers: map[int]bool{33: true}}
	client := setup(t, c)
	d := member(t, parking, 33)
	if err := resourceCreate(d, client); err != nil {
		t.Fatal(err)
	}
	if got := c.Members(parking); fmt.Sprint(got) != "[26 33]" {
		t.Fatalf("parking = %v, want [26 33]", got)
	}
	if d.Id() != "3/33" {
		t.Fatalf("id = %q", d.Id())
	}
}

func TestCreateLeavesAServerATenantHolds(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {26}, tenant: {34}}, Servers: map[int]bool{34: true}}
	client := setup(t, c)
	d := member(t, parking, 34)
	if err := resourceCreate(d, client); err != nil {
		t.Fatal(err)
	}
	if len(c.Puts) != 0 || fmt.Sprint(c.Members(tenant)) != "[34]" || fmt.Sprint(c.Members(parking)) != "[26]" {
		t.Fatalf("a server with a tenant was moved: puts %v, parking %v, tenant %v", c.Puts, c.Members(parking), c.Members(tenant))
	}
	if d.Id() != "3/34" {
		t.Fatalf("id = %q (the state is kept)", d.Id())
	}
}

func TestParallelCreatesOnOneClusterAllEndListed(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {}}, Gap: 5 * time.Millisecond}
	client := setup(t, c)
	var wg sync.WaitGroup
	errs := make(chan error, 13)
	for s := 100; s < 113; s++ {
		wg.Add(1)
		go func(s int) {
			defer wg.Done()
			errs <- resourceCreate(member(t, parking, s), client)
		}(s)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := c.Members(parking); len(got) != 13 {
		t.Fatalf("parking has %d of 13: %v", len(got), got)
	}
}

func TestAnotherWritersStalePutIsRepaired(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {26}}, Drop: map[int]int{33: 2}}
	client := setup(t, c)
	if err := resourceCreate(member(t, parking, 33), client); err != nil {
		t.Fatal(err)
	}
	if !fakenetris.Contains(c.Members(parking), 33) || !fakenetris.Contains(c.Members(parking), 26) {
		t.Fatalf("parking = %v", c.Members(parking))
	}
}

func TestAWriterThatAlwaysDropsItFails(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {}}, Drop: map[int]int{33: 100}}
	client := setup(t, c)
	err := resourceCreate(member(t, parking, 33), client)
	if err == nil || !strings.Contains(err.Error(), "still in no cluster") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateParksInTheNewClusterOnlyWhenInNone(t *testing.T) {
	// cluster_id changed (a fresh ResourceData: the old value is unset).
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {33}, 4: {}}, Servers: map[int]bool{33: true, 44: true}}
	client := setup(t, c)
	for _, s := range []int{33, 44} {
		d := member(t, 4, s)
		if !d.HasChange("cluster_id") {
			t.Fatal("test set-up: cluster_id shows no change")
		}
		if err := resourceUpdate(d, client); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.Members(4); fmt.Sprint(got) != "[44]" {
		t.Fatalf("new cluster = %v, want [44] (33 stays where it is)", got)
	}
	if got := c.Members(parking); fmt.Sprint(got) != "[33]" {
		t.Fatalf("old cluster = %v, want [33]", got)
	}
}

func TestDeleteTouchesItsClusterOnly(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {33, 26}, tenant: {34}}}
	client := setup(t, c)
	if err := resourceDelete(member(t, parking, 34), client); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(c.Members(tenant)) != "[34]" || len(c.Puts) != 0 {
		t.Fatalf("a server with a tenant was touched: tenant %v, puts %v", c.Members(tenant), c.Puts)
	}
	if err := resourceDelete(member(t, parking, 33), client); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(c.Members(parking)) != "[26]" {
		t.Fatalf("parking = %v, want [26]", c.Members(parking))
	}
}

func TestImport(t *testing.T) {
	d := Resource().TestResourceData()
	d.SetId("3/33")
	out, err := resourceImport(d, nil)
	if err != nil || out[0].Get("cluster_id").(int) != 3 || out[0].Get("server_id").(int) != 33 {
		t.Fatalf("import: %v %v", out, err)
	}
	for _, bad := range []string{"33", "3/x", "0/33", "3/33/1"} {
		d.SetId(bad)
		if _, err := resourceImport(d, nil); err == nil {
			t.Fatalf("import %q accepted", bad)
		}
	}
}

func TestDataSourceListsTheClusters(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {33}, tenant: {33}, 9: {1}}}
	client := setup(t, c)
	d := schema.TestResourceDataRaw(t, DataResource().Schema, map[string]interface{}{"server_id": 33})
	if err := dataRead(d, client); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(d.Get("cluster_ids")); got != "[3 7]" {
		t.Fatalf("cluster_ids = %s", got)
	}
}

func TestExistsIgnoresWhereTheServerIs(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {}, tenant: {33}}, Servers: map[int]bool{33: true, 26: true}}
	client := setup(t, c)
	d := member(t, parking, 33)
	d.SetId("3/33")
	if ok, err := resourceExists(d, client); !ok || err != nil {
		t.Fatalf("moved to a tenant: exists %v, err %v", ok, err)
	}
	delete(c.Servers, 33)
	if ok, err := resourceExists(d, client); ok || err != nil {
		t.Fatalf("server gone from the listing: exists %v, err %v", ok, err)
	}
}

func TestExistsKeepsTheStateWhenTheListingCannotTell(t *testing.T) {
	// the lookup answers no object and the listing is empty: a controller
	// answering nothing, not a server gone
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {33}}}
	client := setup(t, c)
	d := member(t, parking, 33)
	d.SetId("3/33")
	if ok, err := resourceExists(d, client); err == nil {
		t.Fatalf("exists %v and no error with an empty inventory listing", ok)
	}
}

func TestAFailedUpdateKeepsTheOldCluster(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {}, 4: {}}, FailGet: map[int]bool{4: true}, Servers: map[int]bool{33: true}}
	client := setup(t, c)
	state := &terraform.InstanceState{ID: "3/33", Attributes: map[string]string{"id": "3/33", "cluster_id": "3", "server_id": "33"}}
	diff := &terraform.InstanceDiff{Attributes: map[string]*terraform.ResourceAttrDiff{"cluster_id": {Old: "3", New: "4"}}}
	got, err := Resource().Apply(state, diff, client)
	if err == nil {
		t.Fatal("the update did not fail")
	}
	if got == nil || got.Attributes["cluster_id"] != "3" {
		t.Fatalf("a failed update saved cluster_id %v: the next plan would not try again", got)
	}
}

func TestDeleteOfAGoneClusterIsDone(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{tenant: {34}}}
	client := setup(t, c)
	d := member(t, parking, 33)
	d.SetId("3/33")
	if err := resourceDelete(d, client); err != nil {
		t.Fatalf("delete with parking gone: %v", err)
	}
	c.FailGet[parking] = true
	c.Clusters[parking] = []int{33}
	if err := resourceDelete(d, client); err == nil {
		t.Fatal("delete went on with parking listed but unreadable")
	}
}

func TestDeleteWhenTheLastClusterIsGoneIsDone(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{}}
	client := setup(t, c)
	if err := resourceDelete(member(t, parking, 33), client); err != nil {
		t.Fatalf("delete with no cluster left: %v (a destroy could never finish)", err)
	}
}

func TestDeleteOfARefusedRemoveFails(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{parking: {33}}, Refuse: true}
	client := setup(t, c)
	if err := resourceDelete(member(t, parking, 33), client); err == nil {
		t.Fatal("a refused remove was taken for done: the server stays parked with no resource")
	}
}
