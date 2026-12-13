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

package server

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"

	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/netriswebapi/v2/types/servercluster"
)

// Server cluster membership is a full-list read-modify-write: GET the
// cluster's members, remove one server, PUT the full list back. Two writers
// on one cluster would each GET the same snapshot and the second PUT would
// undo the first, so writes to a cluster are serialized.
var clusterMu sync.Map // clusterID(int) -> *sync.Mutex

func clusterMutex(clusterID int) *sync.Mutex {
	v, _ := clusterMu.LoadOrStore(clusterID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// removeServerFromAllClusters evicts the server from every ServerCluster
// holding it. resourceDelete calls it before the inventory delete:
// bm-extension parks released hosts in a cluster, so deleting the server
// while still a member leaves the controller with a dangling reference.
// No-op when the server holds no membership.
func removeServerFromAllClusters(clientset *api.Clientset, serverID int) error {
	// The list response carries no members, so membership is read one
	// cluster at a time.
	clusters, err := clientset.ServerCluster().Get()
	if err != nil {
		return err
	}
	for _, c := range clusters {
		if c == nil || c.ID <= 0 {
			continue
		}
		if err := evictFromCluster(clientset, c.ID, serverID); err != nil {
			return err
		}
	}
	return nil
}

func evictFromCluster(clientset *api.Clientset, clusterID, serverID int) error {
	mu := clusterMutex(clusterID)
	mu.Lock()
	defer mu.Unlock()

	// An error here is propagated, not skipped: a cluster that vanished
	// between list and read makes the retry's re-list drop it, while a
	// transient API failure silently skipped would delete the server with
	// membership dangling.
	cluster, err := clientset.ServerCluster().GetByID(clusterID)
	if err != nil {
		return err
	}
	if cluster == nil || cluster.ID <= 0 {
		return fmt.Errorf("server cluster %d not found", clusterID)
	}

	var servers []servercluster.Servers
	found := false
	for _, s := range cluster.Servers {
		if s.ID == serverID {
			found = true
			continue
		}
		servers = append(servers, servercluster.Servers{ID: s.ID})
	}
	if !found {
		return nil
	}
	if servers == nil {
		servers = []servercluster.Servers{}
	}
	update := &servercluster.ServerClusterU{Tags: cluster.Tags, Servers: servers}
	js, _ := json.Marshal(update)
	log.Println("[DEBUG] evicting server from cluster", clusterID, string(js))
	reply, err := clientset.ServerCluster().Update(cluster.ID, update)
	if err != nil {
		return err
	}
	if reply.StatusCode != 200 {
		return fmt.Errorf("%s", string(reply.Data))
	}
	return nil
}
