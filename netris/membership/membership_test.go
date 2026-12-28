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

package membership_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/netrisai/terraform-provider-netris/netris/internal/fakenetris"
	"github.com/netrisai/terraform-provider-netris/netris/membership"
)

func TestAddListsTheServerOnceAndKeepsTheTags(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {26}}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Add(client, 3, 33); err != nil {
		t.Fatal(err)
	}
	if err := membership.Add(client, 3, 33); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(c.Members(3)); got != "[26 33]" {
		t.Fatalf("members = %s", got)
	}
	if len(c.Puts) != 1 {
		t.Fatalf("a server already listed was written again: %v", c.Puts)
	}
	if fmt.Sprint(c.PutTags) != "[system:parking]" {
		t.Fatalf("the PUT dropped the cluster's tags: %v", c.PutTags)
	}
}

func TestRemoveTakesOnlyThatServerAndSkipsAnAbsentOne(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {26, 33, 34}}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Remove(client, 3, 33); err != nil {
		t.Fatal(err)
	}
	if err := membership.Remove(client, 3, 33); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(c.Members(3)); got != "[26 34]" {
		t.Fatalf("members = %s", got)
	}
	if len(c.Puts) != 1 {
		t.Fatalf("removing an absent server wrote: %v", c.Puts)
	}
}

func TestClustersOfListsEveryClusterHoldingTheServer(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}, 6: {33, 26}, 4: {26}}}
	client := c.Start(t)
	membership.Warm(client)
	in, err := membership.ClustersOf(client, 33)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(in) != "[3 6]" {
		t.Fatalf("clusters of 33 = %v", in)
	}
}

func TestClustersOfFailsWhenOneClusterCannotBeRead(t *testing.T) {
	// a skipped cluster could hide the membership that decides
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {}, 6: {33}}, FailGet: map[int]bool{6: true}}
	client := c.Start(t)
	membership.Warm(client)
	if in, err := membership.ClustersOf(client, 33); err == nil {
		t.Fatalf("got %v and no error with cluster 6 unreadable", in)
	}
	if err := membership.EnsureParked(client, 3, 33); err == nil {
		t.Fatal("parked with cluster 6 unreadable")
	}
	if len(c.Puts) != 0 {
		t.Fatalf("wrote without knowing every cluster: %v", c.Puts)
	}
}

func TestAMissingClusterIsAnError(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {}}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Add(client, 9, 33); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestARefusedWriteIsAnError(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {}}, PutStatus: http.StatusBadRequest}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Add(client, 3, 33); err == nil {
		t.Fatal("a refused PUT was taken as done")
	}
}

func TestRemovingTheLastMemberSendsAnEmptyList(t *testing.T) {
	// null, not [], would not empty the cluster
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Remove(client, 3, 33); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.PutBody, `"servers":[]`) {
		t.Fatalf("PUT body = %s", c.PutBody)
	}
}

func TestAnEmptyClusterListingIsNoAnswer(t *testing.T) {
	// "in no cluster" from an empty listing would park a tenant's server
	c := &fakenetris.Controller{Clusters: map[int][]int{}}
	client := c.Start(t)
	membership.Warm(client)
	if in, err := membership.ClustersOf(client, 33); err == nil {
		t.Fatalf("got %v and no error from an empty listing", in)
	}
}

func TestANullReplyIsAnErrorNotAPanic(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, NullGet: map[int]bool{3: true}}
	client := c.Start(t)
	membership.Warm(client)
	if _, err := membership.ClustersOf(client, 33); err == nil {
		t.Fatal("ClustersOf: a body of null was taken for an answer")
	}
	if err := membership.Add(client, 3, 44); err == nil {
		t.Fatal("Add: a body of null was taken for an answer")
	}
	if err := membership.Remove(client, 3, 33); err == nil {
		t.Fatal("Remove: a body of null was taken for an answer")
	}
	if len(c.Puts) != 0 {
		t.Fatalf("wrote after an unreadable reply: %v", c.Puts)
	}
}

func TestAnUntaggedClusterIsWrittenWithEmptyTags(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, Untagged: map[int]bool{3: true}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Add(client, 3, 44); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.PutBody, `"tags":[]`) {
		t.Fatalf("PUT body = %s, want tags []", c.PutBody)
	}
}

func TestAVanishedClusterIsNotNoCluster(t *testing.T) {
	// 33 is in tenant cluster 7, which answers no object while still listed.
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {}, 7: {33}}, Vanished: map[int]bool{7: true}}
	client := c.Start(t)
	membership.Warm(client)
	if _, err := membership.ClustersOf(client, 33); err == nil {
		t.Fatal("a cluster answering no object was read as not holding the server")
	}
	if err := membership.EnsureParked(client, 3, 33); err == nil {
		t.Fatal("parked a server a tenant cluster may hold")
	}
	if len(c.Puts) != 0 {
		t.Fatalf("wrote: %v", c.Puts)
	}
}

func TestA200WithIsSuccessFalseIsAnError(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, Refuse: true}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Remove(client, 3, 33); err == nil {
		t.Fatal("Remove: a 200 with isSuccess false was taken for success")
	}
	if err := membership.Add(client, 3, 44); err == nil {
		t.Fatal("Add: a 200 with isSuccess false was taken for success")
	}
}

func TestASharedMemberStaysShared(t *testing.T) {
	c := &fakenetris.Controller{Clusters: map[int][]int{3: {33}}, Shared: map[int]bool{33: true}}
	client := c.Start(t)
	membership.Warm(client)
	if err := membership.Add(client, 3, 44); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.PutBody, `{"id":33,"shared":true}`) {
		t.Fatalf("PUT body = %s: 33 lost shared", c.PutBody)
	}
}
