# ADR-0001: Three processes with gRPC

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

Hive had one process, `bff`. It served the API, stored the users and the git credentials, and used the Docker socket. The Docker socket gives root access to the host, and `bff` was the process that received requests from the network.

The sync is a loop that runs all the time. It must continue when the user interface is not available.

Earlier versions of this decision used NATS with JetStream, and then two processes. The project owner replaced them before the first release.

## Decision

Hive has three processes. Each process has its own container, and all containers use the same image.

| Process | Responsibility | Stored data |
|---|---|---|
| `gateway` | Sends API requests to the other processes and serves the web application | None |
| `auth` | Passkeys, sessions, users, and roles | Users and sessions |
| `reconciler` | Git, Docker, secrets, and the sync | Repositories, source, and sync history |

- `gateway` calls `auth` and `reconciler` with gRPC. No other calls between the processes exist.
- `reconciler` is the only process with the Docker socket and the git credentials.
- `gateway` makes no decision about roles. [ADR-0008](0008-signed-identity-tokens.md) contains the rules for identity.
- The overlay network between the processes is encrypted.

## Options considered

### Option A: One process

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Cost | One container |
| Isolation of the Docker socket | None |
| Independent sync | No. A failure of the API also stops the sync. |

- **Pros:** It is the smallest solution. It has no contracts.
- **Cons:** The process that receives network requests also has root access to the host.

### Option B: Two processes, with sign-in in `gateway`

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Cost | Two containers |
| Isolation of the Docker socket | Good |
| Independent sync | Yes |

- **Pros:** It has fewer containers and no key for identity tokens.
- **Cons:** An attacker who controls `gateway` also controls the users and the roles. `gateway` has a database, so it must stay on one node.

### Option C: Three processes with gRPC (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Cost | Three containers |
| Isolation of the Docker socket | Good |
| Independent sync | Yes |

- **Pros:** The process that receives network requests stores no data and cannot give a role to a user. `gateway` can run on each node and can have more than one replica.
- **Cons:** Each API request needs one more call. There is a key to operate. If `auth` stops, the user interface stops.

### Option D: Processes with NATS and JetStream

| Dimension | Assessment |
|---|---|
| Complexity | High |
| Cost | One more container than the same design with gRPC |
| Isolation of the Docker socket | Good |
| Independent sync | Yes |

- **Pros:** Messages stay in a stream when a process restarts. Many processes can read one event.
- **Cons:** It has one more server, one more store of data, and accounts to operate. A stream with an incorrect subject can write secret values to disk.

## Trade-off analysis

Durable messages do not give a benefit here. The sync compares the real state with git in each cycle, so a lost request causes only a delay.

Option B is lighter than Option C. The benefit of Option C depends on one condition: `gateway` does not decide about roles. If `gateway` makes this decision, the third process adds a container but no protection.

The isolation has a limit. An attacker who controls `gateway` can use the sessions of users who send requests at that time. If one of them is an admin, the attacker can change the source, and a different source can deploy any container.

Hive does not divide `reconciler` into more processes. One sync needs the repositories, the secrets, and Docker at the same time. [ADR-0007](0007-one-module-for-each-area.md) divides it into modules.

## Consequences

- The sync continues when `gateway` or `auth` stops.
- A change to a contract must be compatible while the processes have different versions.
- Each gRPC request must have a timeout.
- A sync request stays only in memory. A restart loses it, but the first sync cycle after the start replaces it.
- `auth` and `reconciler` have one replica each. During an update of `reconciler` or a failure of its node, no sync occurs.
- The rate limit is in the memory of `gateway`. With more than one replica, each replica has its own limit.
- Review this decision if a fourth process must react to events.

## Action items

1. [x] Create `auth` and `gateway`, and remove NATS from `docker-compose.yaml` (phase 1).
2. [x] Create `reconciler` and move the nodes to it (phase 2).
3. [x] Move the repositories to `reconciler` (phase 4).
4. [ ] Add an encrypted overlay network (phase 8).
