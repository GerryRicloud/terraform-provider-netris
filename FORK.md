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
| The SDK fork: omitempty reference fields, an optional VPC on server clusters, the batch FreeUP body; one HTTP transport per client, so connections are reused (each request opened a new connection, through a Teleport tunnel a new tunnel connection: slow, and EOF / reset at higher concurrency), and every response body drained and closed; idle connections close after 4 s (below Node.js's 5 s keep-alive: net/http does not replay a POST, PUT or DELETE on a connection the peer just closed), and the login builds its client under the client's lock (`http/transport_test.go`); afero pinned for SDK v1 | `go.mod` | To offer upstream (netriswebapi) |
| `netris_serverclustertemplate` data source, by name | `serverclustertemplate/datasource.go` | To offer upstream |
| A server cluster's V-Nets: `vnet_gateway`, `vnet_extra_gateway`, `vnet_dhcp_relay`, `vnet_ports` (port or `lag_id`), `vnets` / `vnet_ids`; `netris_vnet_ports` for a V-Net the configuration does not own | `servercluster/` | To offer upstream (asked Netris, 2026-12-13) |
| `servers` optional and owned at runtime (bm-extension moves servers between clusters) | `servercluster/` | Ours: our membership model |
| `netris_vpc_peering` | `vpcpeering/` | To offer upstream (asked Netris, 2026-12-13) |
| A server leaves every cluster before its inventory delete | `server/membership.go` | To offer upstream |
| `netris_servercluster_member`: a server joins its cluster only while it is in no cluster, at create and when `cluster_id` changes (updated in place; it never moves a server), until some cluster lists it (up to 5 writes, each followed by a 3–6 s wait and a read); it reads nothing back but that the server still exists, its delete removes the server from that cluster only (a cluster no longer listed counts as done), import as `<cluster_id>/<server_id>`. `netris_server_clusters` data source: the clusters that list a server. The resource's writes and the server delete's share one per-cluster lock and one read-modify-write (`membership`): a PUT counts only with HTTP 200 and `isSuccess`, members' `shared` flags and an untagged cluster's empty tags kept, an SDK panic on a null reply an error; the SDK's lazily created ServerCluster and Inventory clients built once at configure (`Warm`). Writers outside this package are not serialized: other processes (bm-extension, another workspace) and `netris_servercluster`'s own update (it PUTs the live members when its config leaves `servers` out; it runs in another root than the members); the controller has no atomic add or remove and no version check on the PUT (asked Netris, 2026-12-28) | `clustermember/`, `membership/`, `server/membership.go` | Ours: our parking model (deployment `docs/bmaas/parking-ownership.md`) |
| `2x200` breakout | `port/validate.go` | To offer upstream (the controller stores `2x200`) |
| A port handed back on destroy to the tenant it had before adoption | `port/port.go` | Ours: our port adoption |
| `netris_network_interface`, which replaces the deprecated `netris_port` (Netris, 2026-12-23): the same hand-back on destroy (`initial_tenant_id`), a destroy that keeps the breakout (free-up, then only the tenant changes), import as `<id>[:<initial tenant id>]`; `netris_port` marked deprecated | `networkinterface/`, `port/port.go` | Ours: our port adoption; the importer to offer upstream |
| `netris_network_interface` finds a port that has joined a LAG, which the controller names `swp13s0[in: agg3]`: lookup (data source, create) and the name read back use the part before the bracket | `networkinterface/` | To offer upstream |
| An existence check no longer reads a failed lookup (a timeout, the controller erring) or an empty one (no object, or an object without an ID: the SDK's lookups read no `isSuccess`) as a deletion, nor an object without an ID as there: the kind's listing decides, and only a complete listing without the ID means gone; a listing that fails, does not succeed (`isSuccess` false), is one page of a longer collection (`meta.totalDocs`), answers data that is not a list (an object, which the SDK's loose decoding takes for a list of it; the four v1 kinds are therefore listed raw too, not through the SDK), holds a row without an ID, answers nothing (a body of null) or is empty (any of a kind's listings: a LAG's ports and aggregated ports each) is an error, and the state stays (before, such errors dropped the resource from the state, and the next apply created it again: a link refused as "already in use", dc2 2026-12-24). A lookup whose body is null (the SDK dereferences a nil reply) is an error in Exists, Read and the link import, not a provider crash (`exists.Recovered`, `exists.ReadRecovered`); a check given no listing is an error. A link is matched in its listing by its ID or by its two ports in either order (`exists.LinkEnds`); with no ports in the state (an import) an unlisted ID is an error, and the link import refuses an empty object rather than importing ID 0: the controller keeps a link as two records, one per direction, and lists only one, so the ID a state holds may be the unlisted one (dc2, 2026-12-25: none of 47 state IDs listed). Twenty resources (`netris_` names): `link`, `lag`, `server`, `network_interface`, `port`, `switch`, `controller`, `softgate`, `nat`, `roh` (any error read as gone); `servercluster`, `serverclustertemplate`, `vnet`, `vpc_peering`, `l4lb`, `dhcp_option_set` (the error ignored, no object read as gone); `portgroup`, `routemap`, `bgpobject`, `inventoryprofile` (a failed listing read as not found). The Read of fifteen (`link`, `lag`, `server`, `network_interface`, `port`, `switch`, `controller`, `softgate`, `nat`, `roh`, `servercluster`, `serverclustertemplate`, `vnet`, `vpc_peering`, `dhcp_option_set`; the others already fail when nothing is found) fails, keeping the state, when its lookup answers no object or one without an ID (`exists.NotRead`): before, it wrote ID 0 into the state (from an empty reply) or removed the resource (`servercluster`, `vpc_peering`) or dereferenced nil, after Exists had found the object listed | `exists/`, each resource's Read | To offer upstream |
| The list-based kinds take the same rule: `site`, `tenant`, `user`, `userrole`, `pgroup`, `acl`, `acl2`, `bgp`, `route`, `subnet`, `allocation` are found in their listing at the SDK's address, read raw with the same checks (a failed, unsuccessful, truncated, malformed or empty listing is an error, never gone); `bgp` and `route` filtered by every site as the SDK does (no site listed is an error); `subnet` and `allocation` by entry type at any depth of the IPAM tree; `vpc` by its lookup, then its listing. `acl2` no longer errors on a complete listing without it: it is gone, as every other kind. The Reads of these twelve and of the four v1 kinds turn a panic in the SDK (a body of null) into an error | `exists/`, each resource's Exists and Read | To offer upstream |
| No drift for empty NTP / DNS lists on an inventory profile | `inventoryprofile/` | To offer upstream |
| `fix(sw,link): ignore MAC address case differences in plans` | `sw/`, `link/` | Upstream's (23d340e, on main after v3.6.26), cherry-picked; drops out at the next upstream base |

## Taking a new upstream release

1. Check upstream's controller table (Readme.md) against the controller in use.
2. `git rebase --onto <new tag> <old tag> sanshan` on a new branch; drop any
   commit upstream now carries. The SDK fork (`GerryRicloud/netriswebapi`,
   branch `sanshan`) likewise, on a new branch, onto the SDK commit the new
   release requires; keep each SDK commit a provider tag pins reachable (tag
   it `provider-<provider tag>` in the SDK fork before `sanshan` moves), run
   `go test ./... && go vet ./...` there and push it. Then
   `go mod edit -replace=github.com/netrisai/netriswebapi=github.com/GerryRicloud/netriswebapi@<commit>`
   and `go mod tidy` here.
3. `go build ./...` and `go test -vet=off ./...` (upstream's own code fails
   `go vet`'s format-string check, so `go test` runs with vet off).
4. Tag `v<new tag>-sanshan.1`, update this file's base, and pin the tag in
   the deployment repository. A fork change on the same base is released by
   the next `<n>`.
