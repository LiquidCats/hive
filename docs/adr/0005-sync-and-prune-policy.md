# ADR-0005: Sync and prune policy

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

Hive must have a default reaction to each difference between git and the swarm. The causes are a new commit, a manual change, a removal from git, a stack that already exists, and a failed update. A homelab usually has one admin and no test cluster. A mistake in git must not delete a service that operates correctly.

## Decision

Hive creates and changes automatically. By default, Hive deletes a service or an application only after a decision by an admin.

| Condition | Default reaction |
|---|---|
| A new commit | Hive starts a sync. |
| A manual change to a service that Hive owns | Hive restores the specification from git. |
| A service is no longer in the Compose file | Hive shows `OutOfSync`. An admin starts the prune. |
| An application is no longer in the manifest | Hive shows `Orphaned`. An admin removes the application. |
| A stack with the same name exists, but Hive does not own it | Hive shows `Conflict`. An admin selects "Adopt". |
| Swarm rolls back an update | Hive shows `Failed` and does not try the same commit again. |

An application can change two values in the manifest:

- `sync.auto: false` stops the automatic sync and the correction of drift.
- `sync.prune: true` lets Hive delete services that are no longer in the Compose file.

The removal of a full application always needs an admin, because its policy is no longer in the manifest.

Hive never deletes volumes or secrets as part of a prune or a removal.

## Options considered

### Option A: Automatic sync without prune (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Manual work | Low |
| Risk from an incorrect commit | A bad update, but no removal |

- **Pros:** A usual change needs only a commit. A removal is always intentional.
- **Cons:** Old services stay until an admin acts.

### Option B: Automatic sync with prune

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Manual work | None |
| Risk from an incorrect commit | Hive can delete services |

- **Pros:** The swarm is always equal to git.
- **Cons:** A wrong branch or a deleted line can remove an application.

### Option C: Manual sync

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Manual work | High |
| Risk from an incorrect commit | Low |

- **Pros:** An admin sees each change before the deploy.
- **Cons:** It is not automatic, and drift stays.

## Trade-off analysis

Option A gives the benefit of GitOps for usual work and keeps the dangerous action manual. A user can select the automatic prune of services or the manual sync for each application.

### Rollback

A Compose file can set `update_config.failure_action: rollback`. After a rollback, the service is different from git. A simple loop finds this difference and starts the bad update again, without an end.

Hive prevents this loop:

1. Hive reads `UpdateStatus` of the service. The states that start with `rollback_` show a rollback.
2. Hive writes the failed commit to the sync history.
3. Hive waits for a new commit, a manual sync, or a new value for a secret of the application.
4. After a restart, Hive reads the last event of the application. If there is no event, Hive waits in the same way.

## Consequences

- Hive also corrects `docker service scale`. The number of replicas must be in git.
- To stop a service for maintenance, an admin sets `sync.auto: false` or changes the replicas in git.
- A user can move a stack that exists to Hive without a removal.
- An admin must sometimes remove old services. The user interface must show them clearly.

## Action items

1. [ ] Add sync, ownership, and rollback rules (phase 6).
2. [ ] Add drift correction, adopt, prune, and removal (phase 7).
