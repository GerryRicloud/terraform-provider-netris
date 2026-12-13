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

package servercluster

import (
	"fmt"
	"log"
	"sort"
	"strconv"

	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/netriswebapi/v2/types/vnet"
)

// findVNetByName looks up a V-Net by exact name. Returns error if not found.
func findVNetByName(clientset *api.Clientset, name string) (int, error) {
	vnets, err := clientset.VNet().Get()
	if err != nil {
		return 0, fmt.Errorf("listing V-Nets: %w", err)
	}
	for _, v := range vnets {
		if v.Name == name {
			return v.ID, nil
		}
	}
	return 0, fmt.Errorf("V-Net %q not found", name)
}

// vnetExists reports whether the V-Net still exists. GetByID maps every
// non-200 response to an error, so it cannot distinguish a deleted V-Net
// from a transient failure; gone-detection lists V-Nets and scans for the
// id instead — a successful list without the id is unambiguously gone,
// while an error propagates for the caller to retry rather than guess.
func vnetExists(clientset *api.Clientset, vnetID int) (bool, error) {
	vnets, err := clientset.VNet().Get()
	if err != nil {
		return false, fmt.Errorf("listing V-Nets: %w", err)
	}
	for _, v := range vnets {
		if v.ID == vnetID {
			return true, nil
		}
	}
	return false, nil
}

// replaceVNetGateways replaces all gateways on a V-Net with the given gateways,
// preserving all other fields (ports, sites, tags, etc.).
// Supports multiple gateways per V-Net for dual-stack (IPv4 + IPv6).
func replaceVNetGateways(clientset *api.Clientset, vnetID int, gateways []string) error {
	detail, err := clientset.VNet().GetByID(vnetID)
	if err != nil {
		return fmt.Errorf("fetching V-Net %d: %w", vnetID, err)
	}
	if detail == nil {
		return fmt.Errorf("V-Net %d not found", vnetID)
	}

	update := detailedToVNetUpdate(detail)
	update.Gateways = mergeGatewayList(update.Gateways, gateways)

	reply, err := clientset.VNet().Update(vnetID, &update)
	if err != nil {
		return fmt.Errorf("updating V-Net gateways: %w", err)
	}
	if reply.StatusCode != 200 {
		return fmt.Errorf("updating V-Net gateways (HTTP %d): %s", reply.StatusCode, string(reply.Data))
	}

	log.Printf("[DEBUG] replaceVNetGateways: V-Net %d gateways set to %v", vnetID, gateways)
	return nil
}

// mergeGatewayList is the V-Net's gateway list for the wanted prefixes: the
// gateways it has already, in the controller's own order and with every
// field they have (vlan, DHCP), then the new ones, which take the vlan of
// the V-Net's first gateway — the same segment. So adding a second, third or
// fourth gateway leaves the existing ones as they were, the one the cluster
// created first included.
func mergeGatewayList(existing []vnet.VNetUpdateGateway, wanted []string) []vnet.VNetUpdateGateway {
	want := make(map[string]bool, len(wanted))
	for _, prefix := range wanted {
		want[prefix] = true
	}
	vlan := ""
	if len(existing) > 0 {
		vlan = existing[0].Vlan
	}
	out := make([]vnet.VNetUpdateGateway, 0, len(wanted))
	kept := make(map[string]bool, len(existing))
	for _, g := range existing {
		if want[g.Prefix] && !kept[g.Prefix] {
			out = append(out, g)
			kept[g.Prefix] = true
		}
	}
	for _, prefix := range wanted {
		if !kept[prefix] {
			out = append(out, vnet.VNetUpdateGateway{Prefix: prefix, Vlan: vlan})
			kept[prefix] = true
		}
	}
	return out
}

// groupGatewaysByPostfix groups vnet_gateway set entries by postfix.
// Input: list of {postfix, gateway} maps from a TypeSet.
// Output: map of postfix → list of gateway CIDR strings.
func groupGatewaysByPostfix(entries []interface{}) map[string][]string {
	result := make(map[string][]string)
	for _, item := range entries {
		m := item.(map[string]interface{})
		postfix := m["postfix"].(string)
		gateway := m["gateway"].(string)
		result[postfix] = append(result[postfix], gateway)
	}
	return result
}

// mergeGateways is every gateway per postfix: vnet_gateway's (the ones the
// cluster creates) first, then vnet_extra_gateway's, each group sorted so
// the V-Net update is the same whatever order the sets list them in.
func mergeGateways(primary, extra []interface{}) map[string][]string {
	result := groupGatewaysByPostfix(primary)
	for postfix, gws := range result {
		sort.Strings(gws)
		result[postfix] = gws
	}
	for postfix, gws := range groupGatewaysByPostfix(extra) {
		sort.Strings(gws)
		result[postfix] = append(result[postfix], gws...)
	}
	return result
}

// strPtr returns a pointer to s, or nil if s is empty.
func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// replaceVNetDhcpRelay sets or clears DHCP relay on a V-Net, preserving
// all other fields (ports, sites, tags, gateways, etc.).
func replaceVNetDhcpRelay(clientset *api.Clientset, vnetID int, relay *vnet.VNetDhcpRelay) error {
	detail, err := clientset.VNet().GetByID(vnetID)
	if err != nil {
		return fmt.Errorf("fetching V-Net %d: %w", vnetID, err)
	}
	if detail == nil {
		return fmt.Errorf("V-Net %d not found", vnetID)
	}

	update := detailedToVNetUpdate(detail)
	update.DhcpRelay = relay

	reply, err := clientset.VNet().Update(vnetID, &update)
	if err != nil {
		return fmt.Errorf("updating V-Net DHCP relay: %w", err)
	}
	if reply.StatusCode != 200 {
		return fmt.Errorf("updating V-Net DHCP relay (HTTP %d): %s", reply.StatusCode, string(reply.Data))
	}

	log.Printf("[DEBUG] replaceVNetDhcpRelay: V-Net %d relay set", vnetID)
	return nil
}

// groupDhcpRelayByPostfix builds a map of postfix → VNetDhcpRelay from
// vnet_dhcp_relay set entries.
func groupDhcpRelayByPostfix(entries []interface{}) map[string]*vnet.VNetDhcpRelay {
	result := make(map[string]*vnet.VNetDhcpRelay)
	for _, item := range entries {
		m := item.(map[string]interface{})
		postfix := m["postfix"].(string)
		relay := &vnet.VNetDhcpRelay{
			Enabled:       m["enabled"].(bool),
			PrimaryAddr:   strPtr(m["primary"].(string)),
			SecondaryAddr: strPtr(m["secondary"].(string)),
		}
		if vpcID := m["vpc_id"].(int); vpcID > 0 {
			relay.Vpc = &vnet.IDName{ID: vpcID}
		}
		result[postfix] = relay
	}
	return result
}

// staticPort is one declared static member of a V-Net: a switch port by
// name ("port@switch"), or a LAG by its ID. A LAG is referenced by ID only:
// once a port joins a LAG the controller renames it ("swp1s0[in: agg23]"),
// and under MC-LAG one LAG spans two switches, so no "port@switch" name
// stands for it (netris_lag, Netris's dc2 twin, 2026-12-12).
type staticPort struct {
	Name     string // "port@switch"; empty for a LAG
	LagID    int    // the LAG's ID; 0 for a switch port
	Untagged bool
}

// key identifies a member across the declared list and the V-Net's own.
func (p staticPort) key() string {
	if p.LagID > 0 {
		return "lag:" + strconv.Itoa(p.LagID)
	}
	return p.Name
}

// portEntry reads one vnet_ports entry: exactly one of port and lag_id.
func portEntry(m map[string]interface{}) (staticPort, error) {
	name, _ := m["port"].(string)
	lagID, _ := m["lag_id"].(int)
	if (name == "") == (lagID == 0) {
		return staticPort{}, fmt.Errorf("a vnet_ports entry takes exactly one of port (%q) and lag_id (%d)", name, lagID)
	}
	if lagID < 0 {
		return staticPort{}, fmt.Errorf("vnet_ports lag_id must be positive, got %d", lagID)
	}
	return staticPort{Name: name, LagID: lagID, Untagged: m["untagged"].(bool)}, nil
}

// groupPortsByPostfix groups vnet_ports set entries by postfix. Entries are
// deduplicated by member (last one wins) — the schema set hash includes
// the untagged flag, so the same member could otherwise appear twice.
func groupPortsByPostfix(entries []interface{}) (map[string][]staticPort, error) {
	result := make(map[string][]staticPort)
	index := make(map[string]map[string]int) // postfix → member key → result index
	for _, item := range entries {
		m := item.(map[string]interface{})
		postfix := m["postfix"].(string)
		port, err := portEntry(m)
		if err != nil {
			return nil, err
		}
		if index[postfix] == nil {
			index[postfix] = make(map[string]int)
		}
		if i, ok := index[postfix][port.key()]; ok {
			result[postfix][i] = port
			continue
		}
		index[postfix][port.key()] = len(result[postfix])
		result[postfix] = append(result[postfix], port)
	}
	return result, nil
}

// detailPortKeys are the keys a V-Net's existing member answers to: its
// "port@switch" name, and its ID as a LAG (a LAG member carries the LAG's ID).
func detailPortKeys(p vnet.VNetDetailedPort) []string {
	keys := []string{fmt.Sprintf("%s@%s", p.Port, p.SwitchName)}
	if p.ID > 0 {
		keys = append(keys, "lag:"+strconv.Itoa(p.ID))
	}
	return keys
}

// mergePortList is the V-Net's member list with the declared static members
// attached (refreshed when already there) and the previously declared ones
// no longer declared (oldPorts) removed; every other member — programmed by
// server cluster membership, or declared elsewhere — is kept as it is.
// Untagged members of a global-vlan V-Net are submitted with the global vlan
// id (same convention as the netris_vnet resource). It returns the list and
// how many members were dropped.
func mergePortList(existing []vnet.VNetDetailedPort, vnetVlan int, ports []staticPort, oldPorts []staticPort) ([]vnet.VNetUpdatePort, int) {
	drop := make(map[string]bool, len(oldPorts))
	for _, p := range oldPorts {
		drop[p.key()] = true
	}
	for _, p := range ports {
		delete(drop, p.key())
	}

	kept := make([]vnet.VNetUpdatePort, 0, len(existing)+len(ports))
	keptIndex := make(map[string]int, len(existing)*2)
	dropped := 0
	for _, p := range existing {
		keys := detailPortKeys(p)
		gone := false
		for _, k := range keys {
			if drop[k] {
				gone = true
			}
		}
		if gone {
			dropped++
			continue
		}
		for _, k := range keys {
			keptIndex[k] = len(kept)
		}
		// An existing member goes back by its ID alone, as the netris_vnet
		// resource sends one: a LAG's listed name is no "port@switch"
		// ("agg14[swp14s0@leaf-01, swp14s0@leaf-02]" on both switches,
		// Netris's dc2 twin, 2026-12-13). The name stays for a member the
		// controller lists without an ID.
		name := keys[0]
		if p.ID > 0 {
			name = ""
		}
		kept = append(kept, vnet.VNetUpdatePort{
			Access:     p.Access,
			AccessMode: p.AccessMode,
			Name:       name,
			ID:         p.ID,
			Lacp:       p.Lacp,
			Maccount:   p.MacCount,
			State:      p.State.Value,
			Untagged:   p.Untagged,
			Vlan:       p.Vlan,
		})
	}

	newVlan := ""
	if vnetVlan > 0 {
		newVlan = strconv.Itoa(vnetVlan)
	}
	for _, p := range ports {
		if i, ok := keptIndex[p.key()]; ok {
			kept[i].AccessMode = p.Untagged
			kept[i].Untagged = p.Untagged
			kept[i].State = "active"
			continue
		}
		vlan := ""
		if p.Untagged {
			vlan = newVlan
		}
		kept = append(kept, vnet.VNetUpdatePort{
			Name:       p.Name,
			ID:         p.LagID,
			AccessMode: p.Untagged,
			Untagged:   p.Untagged,
			Vlan:       vlan,
			State:      "active",
		})
		keptIndex[p.key()] = len(kept) - 1
	}
	return kept, dropped
}

// mergeVNetPorts attaches the declared static members to a V-Net
// (mergePortList) in one read-modify-write. Under EVPN multihoming, ports
// from different switches form a multihoming group automatically (no ESI
// knob exists in the API); under MC-LAG a server's legs are one netris_lag,
// declared by its ID.
func mergeVNetPorts(clientset *api.Clientset, vnetID int, ports []staticPort, oldPorts []staticPort) error {
	detail, err := clientset.VNet().GetByID(vnetID)
	if err != nil {
		return fmt.Errorf("fetching V-Net %d: %w", vnetID, err)
	}
	if detail == nil {
		return fmt.Errorf("V-Net %d not found", vnetID)
	}

	update := detailedToVNetUpdate(detail)
	var dropped int
	update.Ports, dropped = mergePortList(detail.Ports, detail.Vlan, ports, oldPorts)

	reply, err := clientset.VNet().Update(vnetID, &update)
	if err != nil {
		return fmt.Errorf("updating V-Net ports: %w", err)
	}
	if reply.StatusCode != 200 {
		return fmt.Errorf("updating V-Net ports (HTTP %d): %s", reply.StatusCode, string(reply.Data))
	}

	log.Printf("[DEBUG] mergeVNetPorts: V-Net %d members merged (%d declared, %d dropped)", vnetID, len(ports), dropped)
	return nil
}

// detailedToVNetUpdate converts a VNetDetailed response to a VNetUpdate request,
// preserving all existing fields. Used when updating a single field (e.g. gateway)
// on a V-Net managed by a server cluster template.
func detailedToVNetUpdate(v *vnet.VNetDetailed) vnet.VNetUpdate {
	sites := make([]vnet.VNetUpdateSite, len(v.Sites))
	for i, s := range v.Sites {
		sites[i] = vnet.VNetUpdateSite{ID: s.ID, Name: s.Name}
	}

	ports := make([]vnet.VNetUpdatePort, len(v.Ports))
	for i, p := range v.Ports {
		ports[i] = vnet.VNetUpdatePort{
			Access:     p.Access,
			AccessMode: p.AccessMode,
			Name:       p.Name,
			ID:         p.ID,
			Lacp:       p.Lacp,
			Maccount:   p.MacCount,
			State:      p.State.Value,
			Untagged:   p.Untagged,
			Vlan:       p.Vlan,
		}
	}

	guestTenants := make([]vnet.VNetUpdateGuestTenant, len(v.GuestTenants))
	for i, gt := range v.GuestTenants {
		guestTenants[i] = vnet.VNetUpdateGuestTenant{ID: gt.ID, Name: gt.Name}
	}

	gateways := make([]vnet.VNetUpdateGateway, len(v.Gateways))
	for i, g := range v.Gateways {
		gateways[i] = vnet.VNetUpdateGateway{
			Prefix:         g.Prefix,
			Vlan:           g.Vlan,
			DHCPEnabled:    g.DHCPEnabled,
			DHCPLeaseCount: g.DHCPLeaseCount,
			DHCP:           g.DHCP,
		}
	}

	portTags := make([]vnet.VNetPortTag, len(v.PortTags))
	copy(portTags, v.PortTags)

	tags := make([]string, len(v.Tags))
	copy(tags, v.Tags)

	return vnet.VNetUpdate{
		Name:         v.Name,
		IPFamily:     v.IPFamily,
		NativeVlan:   v.NativeVlan,
		Ports:        ports,
		Provisioning: v.Provisioning,
		Sites:        sites,
		State:        v.State,
		Vlans:        v.Vlans,
		Vlan:         v.Vlan,
		Tags:         tags,
		PortTags:     portTags,
		Gateways:     gateways,
		GuestTenants: guestTenants,
		VxlanID:      v.VxlanID,
		DhcpRelay:    v.DhcpRelay,
		Dhcpv6Relay:  v.Dhcpv6Relay,
		IPv6ND:       v.IPv6ND,
	}
}
