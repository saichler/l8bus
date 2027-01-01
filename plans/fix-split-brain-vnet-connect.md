# Fix: split brain of a service when vnets connect after it is active

Status: **approved and implemented** (Phases 0 to 3, and the routing loop fix of section 11).
Phase 4 is edited in `kindctl` but not built or committed. The cluster and `go/e2e` checks of
Phase 5 have not been run.

## 1. Problem

Terms: only a **service** has a leader and followers. Each instance of a service runs on a
vnic/vnicvnet and takes part in the election under that uuid. Vnets and vnics have no leader;
they carry the election messages. "Leader mark" is a vnet's record of which instance leads a
service, used to route `M_Leader` messages.

Services activate while the vnets are not connected yet, so the instances of one service elect
only among those they can reach. When the vnets connect, the leaders do not merge: with 3
vnets and 2 instances behind each, one service has 3 leader instances with 2 participants each
(expected: 1 leader instance, 6 participants seen by every instance).

### Causes, from the code

| # | Where | Cause |
|---|---|---|
| C1 | `l8bus` `vnet/SwitchTable.go` `addVNic` | A new vnet link exchanges routes only: `vnic uuid -> vnet uuid`. Services are sent once, by `Service_Add` at activation, to the vnets connected at that moment. The peer never gets the earlier ones, so it cannot forward election multicasts to them. |
| C2 | `l8services` `ServiceLeaderElection.go` `startElection` | It returns when the local instance is already the leader. A leader instance that gets an election request from a lower uuid answers `ElectionResponse` but does not announce. Re-triggering elections alone changes nothing for leaders. |
| C3 | same file, `handleLeaderAnnouncement` | Any announcement is accepted, so a lower-uuid leader instance ends a higher uuid's election or overwrites a higher leader. |
| C4 | same file, `handleLeaderHeartbeat` | Any heartbeat overwrites `leaderUuid`. Two leader instances overwrite each other and both keep sending. |
| C5 | `vnet/Services.go` `addService` | The vnet marks the last instance that said it is the leader. A loser's late leader message can leave `M_Leader` pointing at the loser. |
| C6 | `vnet/SwitchTable.go` `addVNic` | The existing `TriggerElections` call runs only for the services of the vnicvnet. The services on the vnics are not told, a leader instance ignores it (C2), and it runs before `publishRoutes`. |
| C7 | `vnet/Services.go` with `sendLeader` | Each side has its own leader mark. `sendLeader` covers only the services the winner runs, and `Leader: false` cannot clear a mark. For a service of the group that the winner does not run, the two vnets keep different marks. |

Example of C7: services `S1` and `S2` share a group. Before any link, the group instance on
vnic `a` (behind vnet A) leads, and so does the one on vnic `b` (behind vnet B); both vnics run
`S2`, so vnet A marks `a` and vnet B marks `b`. vnic `c` (behind vnet C) has the highest uuid
and runs only `S1`. The instance on `c` wins the group election and its leader message covers
only `S1`, so vnet A still marks `a` for `S2` and vnet B still marks `b`.

## 2. Relation to `fix-split-brain-election.md`

That plan covers a different trigger: `health.Activate` runs in the VNic constructor, before
the VNic is connected. It is not implemented (`EnqueueElection` is not in the code). This plan
does **not** implement it. The rules of Phase 2 should also reconcile two leader instances of a
service that can hear each other, but this plan does not test that case.

## 3. Design

On a new vnet link, each side does the following over that link, in this order:

1. Sends its routes (existing `publishRoutes`, moved before the next two steps).
2. Sends the services of its own vnics and of its vnicvnet, as `Service_Add` with
   `Publish: false`, `VnetUuid` set to the sending vnet, and `Leader: true` where it has a
   leader mark.
3. Sends a `LeaderChallenge` system message.

A vnet that gets the challenge passes it to its vnics and its vnicvnet, and the services on them
run their elections again. The instance with the highest UUID wins, as today. The peer processes system messages from one queue in order, so
it has the services before it elects.

Leader marks in the vnet (C7): when a `Leader: true` comes from this exchange and another uuid
is already marked, the higher uuid keeps the mark, so both vnets end with the same one. The
exchange message has the action `PATCH`. A live leader message (`POST`) replaces the mark as
before, so failover to a lower uuid still works. `VnetUuid` cannot tell them apart: since
`l8services` `88acd57` every service message has it. Test: `TestLeaderMark_test.go`.

Convergence rules in `l8services`:

| Event | Rule |
|---|---|
| Re-election, the local instance is the leader | Announce again (announcement + leader message to the vnets). |
| Election request from a lower uuid, received by a leader instance | Answer and announce. |
| Announcement from a lower uuid, received by a leader instance | Keep leadership and announce again. |
| Announcement from a lower uuid, received while electing | Ignore it; the election goes on. |
| Heartbeat from a lower uuid, received by a leader instance | Ignore it. |
| Heartbeat from a higher uuid, received by a leader instance | Step down and monitor that leader. |

No new message type and no change in `l8types`: `LeaderChallenge` already exists and nothing
sends it today. A challenge from the vnet is marked by service name `SysMsg`.

Assumption: vnets form a full mesh, which is what discovery builds. Routes and services
travel one hop only, today and in this plan.

## 4. Duplication audit

| Duplicate | Action |
|---|---|
| `vnet/Notifications.go` builds the same `SysMsg` message in `publishRoutes`, `publishRemovedRoutes` and `publishSystemMessage`; this plan needs a 4th | Extract one helper (Phase 0). |
| "Announce" is a multicast plus `sendLeader`, inline in `startElection`; this plan needs 3 more callers | Extract `announce()` (Phase 0). |
| Re-election would repeat the register/query/debounce steps of `triggerElections` | Call `triggerElections`; do not copy it. |

## 5. Phases

### Phase 0: refactoring, no behavior change

- `ServiceLeaderElection.go` is 675 lines; the limit is 500. Split it before adding to it:
  - `ServiceLeaderElection.go`: types, `startElection`, `announce`, accessors, `canVote`, `Shutdown`.
  - `ServiceElectionHandlers.go`: the `handle*` functions.
  - `ServiceElectionHeartbeat.go`: `startHeartbeat`, `startHeartbeatMonitor`, `stopTimers`.
- Add `announce()` and use it in `startElection`.
- `vnet/Notifications.go`: add the `SysMsg` builder helper and use it in the three functions.

Gate: `go/tests` of `l8bus` and `l8services` give the same results as before the change.

### Phase 1: a test that fails

`l8bus/go/tests/TestSplitBrain_test.go`, through the public API only:

1. Start 3 vnets without connecting them, 2 vnics on each. Two stateful transactional
   services in one group: `S1` on every vnic. `S2` on the highest-uuid vnic of the two vnets
   that do not hold the highest uuid of all, so the final winner does not run `S2`.
2. Poll until the group has a separate leader instance behind each vnet.
3. Connect the vnets with `ConnectNetworks`.
4. Poll until every instance reports the highest uuid as the group leader and 6 participants.
5. Send a `Leader` request for `S1` from every vnic and check that the leader instance handles it (C5).
6. Send a `Leader` request for `S2` from every vnic and check that the same instance handles all
   of them (C7).

All waits use `WaitForCondition`. No fixed sleeps. Expected before Phase 2: fails at step 4.

### Phase 2: `l8services`, convergence

- `ServiceManager.go`: keep one record per election started (`elections sync.Map`).
- `ServiceActivate.go`: `triggerElections` stores the record.
- New `ServiceReElection.go`: `reElect` calls `triggerElections` for each record, and
  `announce` once for each group whose leader is the local instance.
- `ServiceElectionHandlers.go`: the rules of section 3; a challenge with service name
  `SysMsg` calls `reElect`.

### Phase 3: `l8bus`, the trigger on connect

- New `vnet/VnetPeerSync.go`: `syncPeer` (send local services, then the challenge) and
  `challengeLeaders` (forward to local vnics, then handle it in the vnicvnet).
- `vnet/Services.go`: list the services of the local vnics and the vnicvnet with their leader
  marks; apply the higher-uuid rule to a mark that comes from another vnet's exchange.
- `vnet/SwitchTable.go` `addVNic`, external vnet branch: `publishRoutes`, then `syncPeer`,
  then the existing `TriggerElections`.
- `vnet/VNetSystem.go`: handle `LeaderChallenge` before reading the system message body.

### Phase 4: remove the workaround in `kindctl`

The vnic pods wait for the vnets to connect before they create their vnic, which hides this bug.

- `go/node/main.go`: remove `waitForMesh`.
- `k8s/l8test.yaml`: remove `VNET_CONTROL_PORT` and `VNET_PEERS` from the vnic pods.
- `go/node/Dockerfile`, `go/vnet/Dockerfile`, `go/deploy.sh`: build `l8services` from the
  local checkout, as is done for `l8bus`, so the cluster runs the fix before it is pushed.

### Phase 5: final verification

| Check | Pass condition |
|---|---|
| `TestSplitBrain`, 10 runs | 10 of 10 pass |
| `l8bus/go/tests`, all | pass |
| `l8services/go/tests`, all | no failure that is not also there before the change |
| `go build ./...` and `go vet` in both repos | build succeeds, no new vet finding |
| `wc -l` on every touched file | 500 or less |
| Cluster redeploy without the mesh wait, 3 times | for each service, one leader instance and the same participants seen by every instance, each time |
| `go/e2e` functional and scale suites | pass |
| `go/e2e` recovery suite | `TestLeader` is expected to still fail after `TestReconnect` (separate bug, section 8) |

## 6. Traceability

| # | Gap / action item | Platform | Phase |
|---|---|---|---|
| 1 | C1: services not sent to a new vnet peer | vnet | 3 |
| 2 | C2: re-election skips leaders | services | 2 |
| 3 | C3: lower announcement accepted | services | 2 |
| 4 | C4: heartbeats overwrite the leader | services | 2 |
| 5 | C5: vnet leader entry points at the loser | services + vnet | 2, tested in 1 and 5 |
| 6 | C6: the trigger on connect does not reach the vnics | vnet | 3 |
| 6a | C7: vnets keep different leader marks | vnet | 3, tested in 1 and 5 |
| 7 | File over 500 lines | services | 0 |
| 8 | Duplicated message building and announce | vnet + services | 0 |
| 9 | No test for the split brain | tests | 1 |
| 10 | Workaround hides the bug | kind cluster | 4 |
| 11 | End-to-end verification | tests + kind cluster | 5 |

There is no UI, so there are no desktop or mobile items.

## 7. Rule compliance (`l8book/ai/layer-8-guide-lines.md`)

| Rule | How this plan meets it |
|---|---|
| PlanRequirements | Plan in `./plans/`, audit, Phase 0, traceability, final verification; waits for approval. |
| Maintainability | Files split to 500 lines or less; shared helpers instead of copies. |
| NoGoGenerics | None used. |
| TestLocationAndApproach | New test in `go/tests/`, system API only. `go/e2e` stays outside `go/tests/` because you asked for it there. |
| ReportInfraBugs | The `kindctl` workaround is removed (Phase 4). |
| VendorAndGit | No vendor edits, no commits, no module commands in the repos. With no committed `go.mod`, tests run from a copy in a scratch folder, where `go mod init` and `tidy` are needed. |
| CleanupTestBinaries | `go build ./...` only. |
| UI, protobuf, mock data, deployment-artifact rules | Do not apply: library change, no new service or image. |

## 8. Not in this plan

- **Reconnect bug:** after a vnic reconnects, the vnet registers only its Health and system
  services again, so a service on that vnic can end with no leader.
- **`VnetUuid` on `Service_Add`:** nothing found that sets it at activation, so the vnet's
  local-instance list would hold only Health and the system group. Not tested.
- **Health records on a new vnet link:** records of the other vnet's vnics arrive with their
  next keep alive (about 25s measured).
- **Pre-connection elections:** see section 2.
- **Partition and heal:** a lost and restored vnet link takes the same code path but is not tested.

## 9. Risks

- **All vnets must be upgraded together.** A vnet without this change reads the challenge as
  an unknown system action and panics (`VNetSystem.go`, `default:` branch).
- **Extra traffic on each new link:** every election on both sides runs again. It grows with
  links times services.
- **Downstream projects** get the fix only after they vendor both `l8bus` and `l8services`.

## 10. Prior evidence

A prototype of Phases 2 and 3 was tried and reverted. It had no higher-uuid rule for leader
marks, it also sent health records, and its test used one service. That test passed 10 of 10
and `l8bus/go/tests` passed 19 of 19. Those results do not cover the design above; Phase 5
has to show it.

## 11. Added during implementation: routing loop between vnets

A `Unicast("")` or `Request("")` (`M_All`) could bounce between two vnets for ever. Only
`Health` and the system group were recorded as local instances, so a vnet that got the
message from another vnet picked again, and could pick an instance behind the sender. The
loop is in the code before this plan (reproduced on it).

Fix: `vnet/VNetSystem.go` records the services of the vnicvnet and of connected vnics as
local instances on `Service_Add`. Test: `go/tests/TestVnetForward_test.go`.

This was found on an `l8services` checkout that was 3 commits behind. Its `88acd57` already
sets `VnetUuid` on activation, which fills the local instances: `TestVnetForward` passes with
it and without the fix above. The fix is then only needed with an older `l8services`.

## 12. Differences from the design

- `TestSplitBrain` uses non-transactional stateful services, to count which instance handles
  each `M_Leader` message.
- A leader instance that stepped down ignores its own late heartbeat and announcement.
- `DeActivate` removes the election record of the service.
- `M_Leader` messages can loop for a short time while two vnets process crossing leader
  messages. Accepted.

## 13. Verification results

- `TestSplitBrain`: 10 of 10 runs passed (before section 11).
- `l8bus/go/tests`: all pass.
- `l8services/go/tests` (with `88acd57`): `TestBaseService` fails, as it did before this work.
