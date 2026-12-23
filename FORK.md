# The sanshan fork

`GerryRicloud/terraform-provider-netris`, branch `sanshan`: upstream
`netrisai/terraform-provider-netris` at a release tag, plus the commits
below, kept as a short series of whole changes (one commit per change, no
fix-ups) and rebased onto each upstream release we take. The SDK comes from
`GerryRicloud/netriswebapi` (go.mod `replace`).

| | |
|---|---|
| Upstream base | `v3.6.26` |
| Controller | 4.21 (upstream's table: 3.6.25+ needs 4.21+, 3.7.0+ needs 4.23+) |
| Releases | tags `v<upstream>-sanshan.<n>`; the deployment repository builds and pins one (terraform/README.md → Prerequisites), from `v3.6.26-sanshan.1` on |

## What the fork adds

| Change | Where | Status |
|---|---|---|
| The SDK fork: omitempty reference fields, an optional VPC on server clusters, the batch FreeUP body; afero pinned for SDK v1 | `go.mod` | To offer upstream (netriswebapi) |
| `netris_serverclustertemplate` data source, by name | `serverclustertemplate/datasource.go` | To offer upstream |
| A server cluster's V-Nets: `vnet_gateway`, `vnet_extra_gateway`, `vnet_dhcp_relay`, `vnet_ports` (port or `lag_id`), `vnets` / `vnet_ids`; `netris_vnet_ports` for a V-Net the configuration does not own | `servercluster/` | To offer upstream (asked Netris, 2026-12-13) |
| `servers` optional and owned at runtime (bm-extension moves servers between clusters) | `servercluster/` | Ours: our membership model |
| `netris_vpc_peering` | `vpcpeering/` | To offer upstream (asked Netris, 2026-12-13) |
| A server leaves every cluster before its inventory delete | `server/membership.go` | To offer upstream |
| `2x200` breakout | `port/validate.go` | To offer upstream (the controller stores `2x200`) |
| A port handed back on destroy to the tenant it had before adoption | `port/port.go` | Ours: our port adoption |
| `netris_network_interface`, which replaces the deprecated `netris_port` (Netris, 2026-12-23): the same hand-back on destroy (`initial_tenant_id`), a destroy that keeps the breakout (free-up, then only the tenant changes), import as `<id>[:<initial tenant id>]`; `netris_port` marked deprecated | `networkinterface/`, `port/port.go` | Ours: our port adoption; the importer to offer upstream |
| `netris_network_interface` finds a port that has joined a LAG, which the controller names `swp13s0[in: agg3]`: lookup (data source, create) and the name read back use the part before the bracket | `networkinterface/` | To offer upstream |
| No drift for empty NTP / DNS lists on an inventory profile | `inventoryprofile/` | To offer upstream |
| `fix(sw,link): ignore MAC address case differences in plans` | `sw/`, `link/` | Upstream's (23d340e, on main after v3.6.26), cherry-picked; drops out at the next upstream base |

## Taking a new upstream release

1. Check upstream's controller table (Readme.md) against the controller in use.
2. `git rebase --onto <new tag> <old tag> sanshan` on a new branch; drop any
   commit upstream now carries.
3. `go build ./...` and `go test -vet=off ./...` (upstream's own code fails
   `go vet`'s format-string check, so `go test` runs with vet off).
4. Tag `v<new tag>-sanshan.1`, update this file's base, and pin the tag in
   the deployment repository.
