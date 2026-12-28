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

// Package fakenetris is a fake Netris controller for this provider's tests:
// server clusters and the inventory, answered as the controller does.
package fakenetris

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	api "github.com/netrisai/netriswebapi/v2"
)

// Controller is a fake Netris controller for tests: server clusters (members by ID) and the inventory, as the
// controller answers them. drop[server] = n: the next n PUTs that list the
// server are followed by another writer's stale PUT that drops it again.
// Gap: a delay between a cluster's GET and its PUT taking effect, so
// unserialized writers interleave.
type Controller struct {
	mu        sync.Mutex
	Clusters  map[int][]int
	Servers   map[int]bool
	Drop      map[int]int
	Gap       time.Duration
	Puts      []string
	FailGet   map[int]bool // GET of these clusters answers 500
	PutStatus int          // a PUT's HTTP status (0: 200)
	PutTags   []string     // the tags of the last PUT
	PutBody   string       // the last PUT's body
	NullGet   map[int]bool // GET of these clusters answers 200 with a body of null
	Untagged  map[int]bool // these clusters carry no tags
	Vanished  map[int]bool // listed, but GET answers no object (deleted mid-operation)
	Refuse    bool         // a PUT answers 200 with isSuccess false, and changes nothing
	Shared    map[int]bool // these servers are members with shared true
}

func (c *Controller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(data interface{}) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": data, "isSuccess": true})
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/api/v2/server-cluster":
		c.mu.Lock()
		var items []map[string]interface{}
		for id := range c.Clusters {
			items = append(items, map[string]interface{}{"id": id})
		}
		c.mu.Unlock()
		reply(items)
	case strings.HasPrefix(path, "/api/v2/server-cluster/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, "/api/v2/server-cluster/"))
		if r.Method == http.MethodGet {
			c.mu.Lock()
			fail := c.FailGet[id]
			c.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			c.mu.Lock()
			null, untagged, vanished := c.NullGet[id], c.Untagged[id], c.Vanished[id]
			c.mu.Unlock()
			if vanished {
				reply(map[string]interface{}{})
				return
			}
			if null {
				_, _ = w.Write([]byte("null"))
				return
			}
			c.mu.Lock()
			members, ok := c.Clusters[id]
			var servers []map[string]interface{}
			for _, s := range members {
				m := map[string]interface{}{"id": s}
				if c.Shared[s] {
					m["shared"] = true
				}
				servers = append(servers, m)
			}
			c.mu.Unlock()
			if !ok {
				reply(map[string]interface{}{})
				return
			}
			cluster := map[string]interface{}{"id": id, "servers": servers}
			if !untagged {
				cluster["tags"] = []string{"system:parking"}
			}
			reply(cluster)
			return
		}
		var body struct {
			Tags    []string           `json:"tags"`
			Servers []struct{ ID int } `json:"servers"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		time.Sleep(c.Gap)
		c.mu.Lock()
		if c.Refuse {
			c.PutBody = string(raw)
			c.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"message": "refused", "isSuccess": false})
			return
		}
		var ids []int
		for _, s := range body.Servers {
			ids = append(ids, s.ID)
		}
		c.Clusters[id] = ids
		c.Puts = append(c.Puts, fmt.Sprintf("%d:%v", id, ids))
		c.PutTags = body.Tags
		c.PutBody = string(raw)
		status := c.PutStatus
		for s, n := range c.Drop {
			if n > 0 && Contains(ids, s) {
				c.Drop[s] = n - 1
				c.Clusters[id] = without(ids, s) // the stale PUT lands after ours
			}
		}
		c.mu.Unlock()
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"message": "refused", "isSuccess": false})
			return
		}
		reply(map[string]interface{}{})
	case r.Method == http.MethodGet && path == "/api/v2/hw":
		c.mu.Lock()
		var items []map[string]interface{}
		for id, ok := range c.Servers {
			if ok {
				items = append(items, map[string]interface{}{"id": id})
			}
		}
		c.mu.Unlock()
		reply(items)
	case strings.HasPrefix(path, "/api/v2/hw/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, "/api/v2/hw/"))
		c.mu.Lock()
		ok := c.Servers[id]
		c.mu.Unlock()
		if !ok {
			reply(map[string]interface{}{})
			return
		}
		reply(map[string]interface{}{"id": id})
	default:
		reply(map[string]interface{}{}) // login and the rest
	}
}

// Contains reports whether ids holds x.
func Contains(ids []int, x int) bool {
	for _, i := range ids {
		if i == x {
			return true
		}
	}
	return false
}

func without(ids []int, x int) []int {
	var out []int
	for _, i := range ids {
		if i != x {
			out = append(out, i)
		}
	}
	return out
}

// Members returns the cluster's member IDs, sorted.
func (c *Controller) Members(id int) []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := append([]int(nil), c.Clusters[id]...)
	sort.Ints(out)
	return out
}

// Start serves the controller and returns a client logged in to it, with
// nil maps made.
func (c *Controller) Start(t *testing.T) *api.Clientset {
	t.Helper()
	c.mu.Lock()
	if c.Servers == nil {
		c.Servers = map[int]bool{}
	}
	if c.Drop == nil {
		c.Drop = map[int]int{}
	}
	if c.Vanished == nil {
		c.Vanished = map[int]bool{}
	}
	if c.Shared == nil {
		c.Shared = map[int]bool{}
	}
	if c.NullGet == nil {
		c.NullGet = map[int]bool{}
	}
	if c.Untagged == nil {
		c.Untagged = map[int]bool{}
	}
	if c.FailGet == nil {
		c.FailGet = map[int]bool{}
	}
	c.mu.Unlock()
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	client, err := api.Client(srv.URL, "test", "test", 10)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
