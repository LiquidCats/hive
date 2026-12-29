# ADR-0003: Secret values only in Docker

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

Applications need passwords and tokens. These values cannot be in git as plain text. The project owner decided that an admin sets a value in the user interface, and that Hive never stores the value in a database.

Docker has two limits. The content of a secret cannot change, and the API never returns the value.

## Decision

Docker is the only system that stores secret values. Hive also keeps the metadata in Docker, as labels.

- `gateway` sends the value to `reconciler` with gRPC. No queue or stream stores the message.
- Each new value makes a new Docker secret, `hive_<name>_v<version>`.
- A Compose file uses the logical name with `external: true`. During a sync, Hive replaces the reference with the newest version.
- After a new value, Hive starts a sync of the applications that use the secret.
- Hive keeps the two newest versions and deletes older versions that no service uses.
- The value does not go into a log, an event, an error message, or a reply.

## Options considered

### Option A: Encrypted values in the database

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Recovery after loss of the swarm | Automatic, with the database and the key |
| Exposure | The database and the key together show all values |

- **Pros:** Hive can create the secrets again.
- **Cons:** Hive becomes a second store of secret values. The project owner refused this option.

### Option B: Values only in Docker (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Recovery after loss of the swarm | An admin enters each value again |
| Exposure | Only Docker, and the containers that use the secret |

- **Pros:** There is one store. Hive needs no table and no new key.
- **Cons:** Hive cannot show, export, or restore a value.

### Option C: Encrypted files in git (SOPS)

| Dimension | Assessment |
|---|---|
| Complexity | High |
| Recovery after loss of the swarm | Automatic, with the key |
| Exposure | A stolen key shows all values in the git history |

- **Pros:** Git contains the full state.
- **Cons:** Users must operate SOPS and its keys. Hive gets a new dependency.

## Trade-off analysis

Option B has the smallest exposure and the smallest quantity of code. Its cost is a manual recovery. Hive makes this easier: the status `Blocked` shows the name of each secret that an application needs.

A rewrite of the reference is necessary because a Docker secret cannot change. It also has a benefit: the Compose file stays valid for `docker stack deploy`.

## Consequences

- An admin must keep the values in a password manager.
- A new value restarts the services that use the secret, because the task template changes.
- Secrets are global, so each application can use each secret.
- The processes must not log gRPC messages, because the messages contain the values.
- Review Option C if users ask for a fully automatic recovery.

## Action items

1. [ ] Add the secret use case, the API, and the Secrets screen (phase 3).
2. [ ] Add a test that no log, error, or reply contains the value (phase 3).
3. [ ] Add the replacement of references to the sync (phase 6).
4. [ ] Describe the manual recovery in the backup guide (phase 8).
