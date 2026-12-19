# Fork patches to upstream core

This fork keeps its own features under `internal/ext/`, `internal/ext/extstate/migrations/`
and `webui/src/features/ext*/` (see `doc/ext-design.md`). Every change to an upstream file
outside those paths must be listed here so upstream changes can be cherry-picked with
known conflict points.

| File | Function / area | Purpose | Requirement |
|---|---|---|---|
| `.gitignore` | — | ignore local data snapshots (`/snapshot-*/`) | R0 |
| `scripts/af-verify.sh` | — | af verification entry point (new file) | R0 |
| `internal/api/ext_hook.go` | `SetExtensionRoutes` | extension route hook (new file) | R1 |
| `internal/api/server.go` | `NewServerWithAddress` | one-line `applyExtensionRoutes` call before the authenticated middleware | R1 |
| `cmd/resin/app_runtime.go` | `resinApp.ext`, `newResinApp`, `buildNetworkServers`, `shutdown` | wire the extension runtime into startup, failure cleanup, and shutdown | R1 |
| `cmd/resin/main_restart_integration_test.go` | extension startup and restart tests | verify configuration routing, persistence, and startup failure cleanup | R1 |
| `internal/topology/pool.go` | `GlobalNodePool`, `SetOnEgressIPChanged` | register an optional egress IP change observer | R2 |
| `internal/topology/feedback.go` | `applyFeedback` | notify the observer of valid egress IP changes after releasing the node map lock | R2 |
| `internal/api/handler_node.go` | `SetNodeListExtension`, `HandleListNodes` | inject an optional node list extension with access to upstream sorting | R2 |
| `cmd/resin/app_runtime.go` | `newResinApp`, `initTopologyRuntime`, `buildNetworkServers`, `startBackgroundServices`, `shutdown` | attach the IP quality runtime and test options to startup and shutdown | R2 |
| `cmd/resin/main.go` | `newGeoIPService` | inject the GeoIP database opener for pinned-port country integration tests | R4d |
| `cmd/resin/main_restart_integration_test.go` | `TestBootstrapRestart_IPQualityChain` | verify startup rechecks migrated quality for restored IPv4 egress and stops all workers on shutdown | R7 |
| `scripts/af-verify.sh` | `ensure_webui_deps`, `run_web` | refresh stale web dependencies and run configured tests before the build | R3 |
| `webui/package.json` | scripts, devDependencies | add the test command and pin Vitest 3.2.7 | R3 |
| `webui/package-lock.json` | npm lockfile | lock Vitest and its dependencies | R3 |
| `webui/tsconfig.app.json` | compilerOptions.types | enable Node types for the web verification tests | R3 |
| `webui/src/i18n/translations.ts` | `EXACT_ZH_TO_EN` | include IP quality translations in both locales while preserving upstream entries | R3 |
| `webui/src/features/nodes/NodesPage.tsx` | `NodesPage`, `applyQualityFilters`, `resetFilters`, `changeSort` | attach the IP quality columns, filters, and sort state to the node list | R3 |
| `webui/src/features/nodes/api.ts` | `listNodes`, `normalizeNode` | send quality query parameters and normalize nullable quality fields | R3 |
| `webui/src/features/nodes/types.ts` | `NodeSortBy`, `NodeSummary`, `NodeListQuery` | expose quality sort, response, and query types | R3 |
| `webui/src/app/routes.tsx` | `AppRoutes` | register the IP quality page route | R3 |
| `webui/src/components/AppShell.tsx` | `navItems` | link to the IP quality page from the side menu | R3 |
| `internal/routing/router.go` | `SetNewAllocationFilter`, `selectLiveRandomRoute` | filter new allocations and carry the checked egress IP into route results and leases | R4b |
| `internal/routing/random.go` | P2C candidate selection | reuse allocation scoring over the allowed fallback candidates | R4b |
| `internal/routing/alloc_filter_test.go` | allocation filter tests | cover new allocations, lease continuity, and fallback validation | R4b |
| `internal/probe/manager.go` | `SetEgressIntervalHint`, `scanEgress` | let a per-node hint shorten the egress probe interval | R4b |
| `internal/probe/egress_hint_test.go` | egress interval hint tests | verify shorter hints apply and longer or invalid hints leave due times unchanged | R4b |
| `cmd/resin/app_runtime.go` | `resinApp.pinport`, `buildNetworkServers`, `shutdown` | start pinned-port wiring and close it before the shared extension database | R4b |
| `cmd/resin/pinport_wiring_test.go` | `TestResinAppPinportWiring`, `TestResinAppPinportStartupFailureReleasesListener` | verify restored listeners, authenticated CONNECT, routing exclusion, probe hints, and startup failure cleanup | R4b |
| `cmd/resin/app_runtime.go` | `buildNetworkServers` | mount pinned-port management routes and supply the GeoIP country lookup | R4d |
| `cmd/resin/app_runtime.go` | `newResinAppWithIPQualityOptions`, `initTopologyRuntime`, `buildNetworkServers` | assemble IP quality with its direct check service and keep the GeoIP opener available for pinned-port tests | R7 |
| `cmd/resin/main_restart_integration_test.go` | extension startup fixtures | seed loopback check service URLs for app startup and restart tests | R7 |
| `cmd/resin/pinport_wiring_test.go` | `newPinportTestFixture`, `TestResinAppPinportStartupFailureReleasesListener` | supply a loopback check service to pinned-port integration tests | R7 |
| `cmd/resin/pinport_api_integration_test.go` | `TestResinAppServesPinnedPortAPI` | use the offline pinned-port fixture and supply the GeoIP opener to the app | R7 |
| `cmd/resin/ctl_integration_test.go` | `TestCtlIntegrationPinnedPorts` | document why the CLI fixture seeds completed quality rows | R7 |
| `webui/src/app/routes.tsx` | `AppRoutes` | register the pinned-port and extension settings page routes | R5 |
| `webui/src/components/AppShell.tsx` | `navItems` | link to pinned ports and extension settings from the side menu | R5 |
| `webui/src/i18n/translations.ts` | `EXACT_ZH_TO_EN` | include pinned-port and extension settings translations in both locales | R5 |
| `cmd/resin/main.go` | `main` | dispatch the `ctl` subcommand to `internal/ext/ctl` | R6 |
| `cmd/resin/ctl.go` | `runCtl` | connect the CLI to the process streams and environment | R6 |
| `cmd/resin/ctl_test.go` | `TestCtlMainEntry` | verify CLI dispatch and exit status through the binary entry point | R6 |
| `webui/src/features/nodes/types.ts` | `NodeSummary` | expose pinned port numbers on node summaries | R5b |
| `webui/src/features/nodes/api.ts` | `normalizeNode` | default omitted or null pinned ports to an empty list | R5b |
| `webui/src/features/nodes/NodesPage.tsx` | `NodesPage` | add SOCKS5 actions with a same-node list hint to the operations section | R5b |
| `webui/src/features/nodes/NodesPage.tsx` | `NodesPage` | apply the extension layout to keep node table headers and short values on one line | R8 |
| `internal/topology/subscription_scheduler.go` | `UpdateSubscription` | prune absent evicted tombstones in `incremental_alive_nodes` mode | R9 |
| `internal/topology/scheduler_test.go` | incremental tombstone tests | verify absent evicted tombstones are pruned and upstream-present tombstones stay evicted | R9 |
| `internal/platform/platform.go` | `EgressFilterFunc`, `SetEgressFilter`, `evaluateNode` | add an optional lock-free egress filter hook for extension platform routing rules | R9 |
| `internal/platform/platform_test.go` | `TestPlatform_SetEgressFilter` | verify platform egress filter evaluation on rebuild and dirty notification | R9 |
| `internal/topology/pool.go` | `SetPlatformEgressFilter`, `RegisterPlatform`, `ReplacePlatform`, `NotifyEgressIPDirty` | propagate the optional egress filter to platforms and trigger per-IP re-evaluation | R9 |
| `internal/topology/pool_test.go` | `TestPool_SetPlatformEgressFilterAndNotifyEgressIPDirty` | verify filter inheritance, replacement preservation, and IP dirty re-evaluation | R9 |
| `cmd/resin/app_runtime.go` | `resinApp.platquality`, `buildNetworkServers`, `shutdown` | start platform quality routing rules before API mounting and detach on shutdown | R9 |
| `cmd/resin/main_restart_integration_test.go` | `TestBootstrapRestart_PlatformQualityRuleChain` | verify platform quality rule CRUD, persistence across restart, and platform view filtering | R9 |

Upstream base: v1.4.1 (`8e9f74e`).
