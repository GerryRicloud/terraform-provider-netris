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
	"fmt"
	"testing"

	"github.com/netrisai/terraform-provider-netris/netris/internal/fakenetris"
	"github.com/netrisai/terraform-provider-netris/netris/membership"
)

func TestDeleteEvictsTheServerFromEveryCluster(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33, 26}, 6: {33}, 4: {26}}}
	client := c.Start(t)
	membership.Warm(client)
	if err := removeServerFromAllClusters(client, 33); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(c.Members(3), c.Members(6), c.Members(4))
	if got != "[26] [] [26]" {
		t.Fatalf("members = %s", got)
	}
	if len(c.Puts) != 2 {
		t.Fatalf("a cluster without the server was written: %v", c.Puts)
	}
}

func TestDeleteStopsOnAClusterItCannotRead(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, FailGet: map[int]bool{3: true}}
	client := c.Start(t)
	membership.Warm(client)
	if err := removeServerFromAllClusters(client, 33); err == nil {
		t.Fatal("went on with a cluster unreadable: the server would be deleted still listed")
	}
}

func TestDeleteGoesOnWhenNoClusterIsLeft(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{}}
	client := c.Start(t)
	membership.Warm(client)
	if err := removeServerFromAllClusters(client, 33); err != nil {
		t.Fatalf("an empty listing blocked the delete: %v (a destroy could never finish)", err)
	}
}

func TestDeleteStopsOnARefusedRemove(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, Refuse: true}
	client := c.Start(t)
	membership.Warm(client)
	if err := removeServerFromAllClusters(client, 33); err == nil {
		t.Fatal("a refused remove was taken for done: the server would be deleted still listed")
	}
}

func TestDeleteStopsOnANullReply(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, NullGet: map[int]bool{3: true}}
	client := c.Start(t)
	membership.Warm(client)
	if err := removeServerFromAllClusters(client, 33); err == nil {
		t.Fatal("a body of null was taken for an answer")
	}
}
