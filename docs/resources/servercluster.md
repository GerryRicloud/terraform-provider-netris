---
page_title: "netris_servercluster Resource - terraform-provider-netris"
subcategory: ""
description: |-
  Creates and manages ServerCluster
---

# netris_servercluster

Creates a Server Cluster from a Server Cluster Template. Only tags and server membership can be updated in place.

## Example Usages

```hcl
resource "netris_servercluster" "dynamic-access" {
  name              = "dynamic-access"
  adminid           = 1
  siteid            = 1
  templateid        = 10
  servers           = [101, 102]
  dynamicvpcgroupid = netris_dynamic_vpc_group.access.id
}
```

A Dynamic VPC Group applies only to untagged L3VPN template objects; UFM/NVLink objects are ignored. Deleting the cluster preserves its group and member VPCs.

Use `vpcmapping` for per-template-object selection:

```hcl
vpcmapping {
  postfix           = "access"
  dynamicvpcgroupid = netris_dynamic_vpc_group.access.id
}
```

Map each VPC-backed template postfix exactly once. Group mappings cannot also specify an existing VPC `id`, `group`, or `name`. Without `dynamicvpcgroupid`, `id = 0` creates a VPC.

## Schema

### Required

- **name** (String) Server Cluster name.
- **adminid** (Number) Admin tenant ID.
- **siteid** (Number) Site ID.
- **templateid** (Number) Server Cluster Template ID.

### Optional

- **vpcid** (Number) Existing VPC ID. Conflicts with `dynamicvpcgroupid`. Omit both and `vpcmapping` to create a new VPC.
- **dynamicvpcgroupid** (Number) Existing Dynamic VPC Group ID. Conflicts with configured `vpcid` and `vpcmapping`. If omitted, adopts the group returned by the controller.
- **vpcmapping** (Block Set) Per-object selection, with required `postfix` and optional `id`, `group`, `name`, or `dynamicvpcgroupid`.
- **vlan** (Block Set) Required `postfix` and `vlan_id` values for template V-Nets whose VLAN mode is `specify`.
- **tags** (Set of String) Tags.
- **servers** (Set of Number) Server IDs at creation. Optional, and owned at
  runtime: membership changed outside Terraform (a provisioning system moving
  servers between clusters) is not drift. (sanshan fork)
- **vnet_gateway** (Block Set) The gateways of a template-created V-Net,
  sent with the cluster's creation (one per V-Net and address family) and
  changed later by V-Net update: `postfix` (the V-Net's name after
  `<cluster>-`, e.g. `frontend`) and `gateway` (CIDR). (sanshan fork)
- **vnet_extra_gateway** (Block Set) More gateways on a V-Net after creation
  (`postfix`, `gateway`): each needs its IPAM subnet first; the V-Net's first
  gateway stays first. (sanshan fork)
- **vnet_dhcp_relay** (Block Set) DHCP relay on a V-Net, applied by V-Net
  update after creation: `postfix`,
  `enabled`, and optional `vpc_id` (where the DHCP servers are), `primary`
  and `secondary` (their addresses). (sanshan fork)
- **vnet_ports** (Block Set) Static members of a V-Net, for hosts outside
  cluster membership: `postfix`, exactly one of `port` (`port@switch`) and
  `lag_id` (a `netris_lag` — under MC-LAG the LAG, not its ports, is the
  member), and `untagged` (default true). Merged into the V-Net; every other
  member is kept. See also the `netris_vnet_ports` resource. (sanshan fork)

### Read-Only

- **vnet_ids** (Map of String) V-Net postfix → V-Net ID. (sanshan fork)
- **vnets** (List of Object) Each V-Net the template created: `postfix`,
  `vlan_id`, `vxlan_id`, `gateway_ip`, `prefix`. (sanshan fork)

## Example: a cluster's V-Net settings (sanshan fork)

A tenant (or parking) cluster: its V-Net's gateway, and DHCP relayed to the
provisioning servers in the service VPC.

```hcl
resource "netris_servercluster" "parking_gpu" {
  name       = "parking-gpu-dc2"
  adminid    = 1
  siteid     = 1
  vpcid      = 12
  templateid = data.netris_serverclustertemplate.gpu.id

  vnet_gateway {
    postfix = "frontend"
    gateway = "10.2.9.1/24"
  }

  vnet_dhcp_relay {
    postfix   = "frontend"
    enabled   = true
    vpc_id    = 11 # the service VPC, where rackd is
    primary   = "10.2.0.16"
    secondary = "10.2.0.17"
  }
}
```

The service cluster: a management server outside membership bound to its
V-Net, under MC-LAG by its LAG.

```hcl
resource "netris_servercluster" "service" {
  name       = "service-cpu-dc2"
  adminid    = 1
  siteid     = 1
  vpcid      = 11
  templateid = data.netris_serverclustertemplate.cpu.id

  vnet_gateway {
    postfix = "frontend"
    gateway = "10.2.0.1/24"
  }

  vnet_ports {
    postfix = "frontend"
    lag_id  = netris_lag.mgmt_01.id
  }
}
```

## Import

Import by Server Cluster name (or numeric API ID):

```sh
terraform import netris_servercluster.dynamic-access dynamic-access
```

Configure the actual `dynamicvpcgroupid` for a single-group import. For mixed clusters, use returned mappings with actual group IDs and resolved VPC IDs; original auto-create recipes cannot be recovered.
