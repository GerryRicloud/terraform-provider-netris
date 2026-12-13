---
page_title: "netris_vpc_peering Resource - terraform-provider-netris"
subcategory: ""
description: |-
  Creates and manages a VPC peering between two VPCs.
---

# netris_vpc_peering

A peering between two VPCs, each side with its inbound prefix lists: what
that VPC accepts from the other. A list is one rule per line, `permit` or
`deny`, a prefix and optional `ge`/`le`. For a side that should accept
nothing, state it (`deny 0.0.0.0/0 le 32`) rather than leave the list
empty: what an empty list does is the controller's choice. (sanshan fork)

## Example Usage

```hcl
resource "netris_vpc_peering" "service_parking" {
  name = "service-parking"

  vpca {
    id                       = 11 # service: accepts parking's subnets
    prefix_list_inbound_ipv4 = "permit 10.2.8.0/24 le 32\npermit 10.2.9.0/24 le 32"
    prefix_list_inbound_ipv6 = "deny ::/0 le 128"
  }

  vpcb {
    id                       = 12 # parking: accepts service's subnet only
    prefix_list_inbound_ipv4 = "permit 10.2.0.0/24 le 32"
    prefix_list_inbound_ipv6 = "deny ::/0 le 128"
  }
}
```

## Schema

### Required

- **name** (String) Name of the VPC peering.
- **vpca** (Block List, Max: 1) Side A: `id` (VPC ID; changing it replaces
  the peering), and optional `prefix_list_inbound_ipv4`,
  `prefix_list_inbound_ipv6` (changed in place).
- **vpcb** (Block List, Max: 1) Side B, as side A.

## Import

Import by the peering's name (or its numeric ID), for one made outside
Terraform:

```sh
terraform import netris_vpc_peering.service_parking service-parking
```
