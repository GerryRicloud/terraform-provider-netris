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
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/terraform-provider-netris/netris/membership"
)

// removeServerFromAllClusters evicts the server from every ServerCluster
// holding it. resourceDelete calls it before the inventory delete:
// bm-extension parks released hosts in a cluster, so deleting the server
// while still a member leaves the controller with a dangling reference.
// No-op when the server holds no membership.
func removeServerFromAllClusters(clientset *api.Clientset, serverID int) error {
	// A listing that fails is an error, not "in no cluster": the server
	// would be deleted still listed. An empty one is no cluster left.
	in, err := membership.ClustersToLeave(clientset, serverID)
	if err != nil {
		return err
	}
	for _, id := range in {
		// An error is returned, not skipped: a transient failure skipped
		// would delete the server with its membership dangling.
		if err := membership.Remove(clientset, id, serverID); err != nil {
			return err
		}
	}
	return nil
}
