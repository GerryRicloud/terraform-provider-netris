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

// Package clustermember: netris_servercluster_member puts a server into a
// server cluster once, when it is created, and never moves it after; and
// netris_server_clusters reads which clusters list a server.
//
// Made for parking (docs/bmaas/parking-ownership.md in the deployment
// repository): Terraform parks a server when it creates it, bm-extension
// moves it to a tenant's cluster and back. So the resource:
//   - creates by adding the server only while it is in no cluster at all,
//     and settles until some cluster lists it (membership.EnsureParked);
//   - checks only that the server still exists (Exists, settled by the
//     inventory listing): where bm-extension put it is no drift, and "in
//     no cluster" is not repaired (bm-extension's create and delete pass
//     through that state); Read reads nothing;
//   - updates cluster_id in place, parking the server in the new cluster
//     only while it is in none (a parking cluster recreated gets a new ID;
//     a replacement would evict servers from their tenants);
//   - deletes by removing the server from cluster_id only, so a server with
//     a tenant is left alone (the server's own delete evicts it from every
//     cluster); a cluster the listing no longer has counts as done.
package clustermember

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/helper/schema"
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/terraform-provider-netris/netris/exists"
	"github.com/netrisai/terraform-provider-netris/netris/membership"
)

// Resource is netris_servercluster_member.
func Resource() *schema.Resource {
	return &schema.Resource{
		Description: "Puts a server into a server cluster once, when created, if it is in no cluster; never moves it after.",
		Schema: map[string]*schema.Schema{
			"cluster_id": {
				Type:        schema.TypeInt,
				Required:    true,
				Description: "The cluster the server is parked in when it is in no cluster. Updatable in place.",
			},
			"server_id": {
				Type:        schema.TypeInt,
				Required:    true,
				ForceNew:    true,
				Description: "The server (inventory) ID.",
			},
		},
		Create: resourceCreate,
		Read:   resourceRead,
		Update: resourceUpdate,
		Exists: resourceExists,
		Delete: resourceDelete,
		Importer: &schema.ResourceImporter{
			State: resourceImport,
		},
	}
}

func resourceCreate(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)
	cluster, server := d.Get("cluster_id").(int), d.Get("server_id").(int)
	if err := membership.EnsureParked(clientset, cluster, server); err != nil {
		return err
	}
	d.SetId(fmt.Sprintf("%d/%d", cluster, server))
	return nil
}

func resourceRead(d *schema.ResourceData, m interface{}) error {
	return nil
}

// resourceExists: the server is gone only when the inventory listing
// answers without it (a failed or empty lookup is no deletion).
func resourceExists(d *schema.ResourceData, m interface{}) (ok bool, err error) {
	defer exists.Recovered("server", d.Id(), &ok, &err)
	clientset := m.(*api.Clientset)
	server := d.Get("server_id").(int)
	unit, err := clientset.Inventory().GetByID(server)
	if err != nil || unit == nil || unit.ID == 0 {
		return exists.Settle("server", server, err, exists.Inventory(clientset))
	}
	return true, nil
}

func resourceUpdate(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)
	cluster, server := d.Get("cluster_id").(int), d.Get("server_id").(int)
	if err := membership.EnsureParked(clientset, cluster, server); err != nil {
		d.Partial(true) // keep the old cluster_id: the next apply tries again
		return err
	}
	return nil
}

func resourceDelete(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)
	cluster := d.Get("cluster_id").(int)
	err := membership.Remove(clientset, cluster, d.Get("server_id").(int))
	if err != nil {
		// The cluster is gone, and the server's place in it: a successful
		// listing without it (empty when it was the last cluster).
		if ids, lerr := exists.ServerClusters(clientset)(); lerr == nil && !contains(ids, cluster) {
			return nil
		}
	}
	return err
}

func contains(ids []int, id int) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func resourceImport(d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
	parts := strings.Split(d.Id(), "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("import ID %q: want <cluster_id>/<server_id>", d.Id())
	}
	cluster, err1 := strconv.Atoi(parts[0])
	server, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || cluster <= 0 || server <= 0 {
		return nil, fmt.Errorf("import ID %q: want <cluster_id>/<server_id>, positive integers", d.Id())
	}
	_ = d.Set("cluster_id", cluster)
	_ = d.Set("server_id", server)
	return []*schema.ResourceData{d}, nil
}

// DataResource is netris_server_clusters: the clusters that list a server.
func DataResource() *schema.Resource {
	return &schema.Resource{
		Description: "The server clusters that list a server (parking, a tenant's, or none).",
		Schema: map[string]*schema.Schema{
			"server_id": {
				Type:     schema.TypeInt,
				Required: true,
			},
			"cluster_ids": {
				Type:     schema.TypeList,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeInt},
			},
		},
		Read: dataRead,
	}
}

func dataRead(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)
	server := d.Get("server_id").(int)
	in, err := membership.ClustersOf(clientset, server)
	if err != nil {
		return err
	}
	if err := d.Set("cluster_ids", in); err != nil {
		return err
	}
	d.SetId(strconv.Itoa(server))
	return nil
}
