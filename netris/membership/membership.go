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

// Package membership holds the server-cluster membership writes every
// resource of this provider shares: the per-cluster lock, reading which
// clusters list a server, adding a server to one and removing it.
//
// Membership is a full-list read-modify-write: GET the cluster, change its
// servers, PUT the whole list back. Two writers on one cluster would each
// GET the same snapshot and the second PUT would undo the first, so writes
// through this package take the cluster's lock. Writers outside it are not
// serialized: other processes (bm-extension, another Terraform workspace)
// and netris_servercluster's own update (which PUTs the live members when
// its config leaves servers out; it runs in another root than the members).
// Callers that need the write to hold verify it afterwards (EnsureParked).
// The Netris API offers no atomic add or remove and no version check on
// the PUT; once it does, these writes should use it.
package membership

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"sort"
	"sync"
	"time"

	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/netriswebapi/v2/types/servercluster"
	"github.com/netrisai/terraform-provider-netris/netris/exists"
)

var clusterMu sync.Map // clusterID(int) -> *sync.Mutex

// clusterMutex is the lock every write to one cluster's member list takes.
func clusterMutex(clusterID int) *sync.Mutex {
	v, _ := clusterMu.LoadOrStore(clusterID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// ClustersOf returns the IDs of every cluster that lists the server,
// sorted. The cluster listing carries no members, so each is read by ID.
// A listing that fails, does not succeed or is empty, and an error reading
// one cluster, are returned, never taken for "in no cluster": that answer
// would park a server a tenant holds.
func ClustersOf(clientset *api.Clientset, serverID int) ([]int, error) {
	return clustersOf(clientset, serverID, false)
}

// ClustersToLeave is ClustersOf for a server about to be deleted: a
// successful but empty listing means no cluster is left to leave (the
// region's last cluster was destroyed first), so the delete goes on rather
// than failing for good. A failed listing is still an error.
func ClustersToLeave(clientset *api.Clientset, serverID int) ([]int, error) {
	return clustersOf(clientset, serverID, true)
}

func clustersOf(clientset *api.Clientset, serverID int, emptyIsNone bool) (in []int, err error) {
	defer recovered("reading the server clusters", &err)
	ids, err := exists.ServerClusters(clientset)()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 && !emptyIsNone {
		return nil, fmt.Errorf("the server cluster listing is empty")
	}
	for _, id := range ids {
		full, err := clientset.ServerCluster().GetByID(id)
		if err != nil {
			return nil, err
		}
		if full == nil || full.ID <= 0 {
			return nil, fmt.Errorf("server cluster %d not found", id)
		}
		for _, s := range full.Servers {
			if s.ID == serverID {
				in = append(in, id)
				break
			}
		}
	}
	sort.Ints(in)
	return in, nil
}

// write sets the cluster's member list to the result of change, under the
// cluster's lock. change returns the new list and whether it differs.
func write(clientset *api.Clientset, clusterID int, change func([]servercluster.Servers) ([]servercluster.Servers, bool)) (err error) {
	defer recovered(fmt.Sprintf("writing server cluster %d", clusterID), &err)
	mu := clusterMutex(clusterID)
	mu.Lock()
	defer mu.Unlock()
	cluster, err := clientset.ServerCluster().GetByID(clusterID)
	if err != nil {
		return err
	}
	if cluster == nil || cluster.ID <= 0 {
		return fmt.Errorf("server cluster %d not found", clusterID)
	}
	current := make([]servercluster.Servers, 0, len(cluster.Servers))
	for _, s := range cluster.Servers {
		current = append(current, servercluster.Servers{ID: s.ID, Shared: s.Shared})
	}
	servers, changed := change(current)
	if !changed {
		return nil
	}
	tags := cluster.Tags
	if tags == nil {
		tags = []string{} // an untagged cluster stays untagged: [] rather than null
	}
	update := &servercluster.ServerClusterU{Tags: tags, Servers: servers}
	js, _ := json.Marshal(update)
	log.Println("[DEBUG] server cluster", clusterID, "members", string(js))
	reply, err := clientset.ServerCluster().Update(cluster.ID, update)
	if err != nil {
		return err
	}
	// A 200 can still carry isSuccess false: the write was refused.
	var answer struct {
		IsSuccess bool `json:"isSuccess"`
	}
	if reply.StatusCode != 200 || json.Unmarshal(reply.Data, &answer) != nil || !answer.IsSuccess {
		return fmt.Errorf("server cluster %d: the controller refused the members (HTTP %d): %s", clusterID, reply.StatusCode, string(reply.Data))
	}
	return nil
}

// recovered, deferred, turns a panic in the SDK into the call's error: the
// SDK dereferences a nil reply (a body of null, which the controller sends)
// inside GetByID, and a panic would crash the provider mid-apply.
func recovered(what string, err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("%s: the controller's reply could not be read: %v", what, p)
	}
}

// Add lists the server in the cluster (no write when it is listed already).
func Add(clientset *api.Clientset, clusterID, serverID int) error {
	return write(clientset, clusterID, func(cur []servercluster.Servers) ([]servercluster.Servers, bool) {
		for _, s := range cur {
			if s.ID == serverID {
				return cur, false
			}
		}
		return append(cur, servercluster.Servers{ID: serverID}), true
	})
}

// Remove takes the server out of the cluster (no write when it is not
// listed there).
func Remove(clientset *api.Clientset, clusterID, serverID int) error {
	return write(clientset, clusterID, func(cur []servercluster.Servers) ([]servercluster.Servers, bool) {
		out := make([]servercluster.Servers, 0, len(cur))
		found := false
		for _, s := range cur {
			if s.ID == serverID {
				found = true
				continue
			}
			out = append(out, s)
		}
		return out, found
	})
}

// Settle is how long EnsureParked waits after a write before it reads the
// membership again (another writer's PUT, read before ours, can land after
// it), stretched by up to as much again at random so that writers that met
// once do not meet again (bm-extension found the jitter is what keeps its
// confirm from failing, netris_backend.py _SETTLE_SECONDS); Tries how often
// it writes before giving up. Variables for the tests.
var (
	Settle = 3 * time.Second
	Tries  = 5
)

// EnsureParked adds the server to clusterID only while it is in no cluster
// at all, and returns once some cluster lists it. A server any cluster
// holds is left where it is: a tenant's cluster (bm-extension deployed it)
// must never be undone by a late park, and a server that bm-extension takes
// from parking to a tenant in between is in a cluster too.
func EnsureParked(clientset *api.Clientset, clusterID, serverID int) error {
	for try := 0; ; try++ {
		in, err := ClustersOf(clientset, serverID)
		if err != nil {
			return err
		}
		if len(in) > 0 {
			return nil
		}
		if try == Tries {
			return fmt.Errorf("server %d is still in no cluster after %d tries to add it to cluster %d (another writer keeps dropping it?)", serverID, Tries, clusterID)
		}
		if try > 0 {
			log.Println("[WARN] server", serverID, "is in no cluster after a write to", clusterID, "; writing again")
		}
		if err := Add(clientset, clusterID, serverID); err != nil {
			return err
		}
		time.Sleep(Settle + time.Duration(rand.Int63n(int64(Settle)+1)))
	}
}

// Warm builds the SDK's ServerCluster and Inventory clients once, before
// Terraform runs resources in parallel: the Clientset creates each on first
// use without a lock, so two goroutines' first calls race (go test -race).
func Warm(c *api.Clientset) {
	c.ServerCluster()
	c.Inventory()
}
