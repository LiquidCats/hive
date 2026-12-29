# ADR-0007: One module for each area

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

The module `bff` contained sign-in, users, repositories, and nodes. Secrets and applications come next. One module for all areas makes it difficult to see which code depends on which other code.

## Decision

Each area has its own module in `internal/modules`. A module is a directory of Go packages. It is not a container.

| Module | Process | Responsibility | Depends on |
|---|---|---|---|
| `gateway` | `gateway` | HTTP server, grpc-gateway, web application | None |
| `auth` | `auth` | Passkeys, sessions, users, roles, identity tokens | None |
| `reconciler` | `reconciler` | Start of the process, gRPC server | The four modules below |
| `nodes` | `reconciler` | Swarm nodes and join information | None |
| `repositories` | `reconciler` | Repositories, credentials, connection check, fetch | None |
| `secrets` | `reconciler` | Secret versions and the search for the newest version | None |
| `applications` | `reconciler` | Source, manifest, sync, status, history | `repositories`, `secrets` |

These rules apply:

- The code of a module is in its own `internal` directory, so the Go compiler refuses an import from a different module.
- The file `module.go` at the root of a module contains only its public functions. These are the migration, the start, the registration of its gRPC service, and the functions for other modules.
- Modules in different processes use gRPC. `gateway` imports only the generated contracts, not the module `auth`.
- `applications` calls `repositories` and `secrets` with usual Go calls, not with gRPC.
- Dependencies go in one direction. If a module must inform a module above it, the `reconciler` module gives it a function at the start.
- A module that stores data has its own SQLite file, migrations, and queries. No module reads the file of a different module.
- Types that more than one module uses are in `internal/kernel`, for example the role and the identity.

## Options considered

### Option A: One module for each process

| Dimension | Assessment |
|---|---|
| Complexity | Low at the start |
| Separation | Only between the processes |
| Operation | Three containers |

- **Pros:** It has the smallest number of packages.
- **Cons:** All areas of `reconciler` can depend on each other.

### Option B: One module for each area, three processes (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Separation | The compiler controls it |
| Operation | Three containers |

- **Pros:** Each area is small and has its own tests. A module can become a process later.
- **Cons:** Each module needs public functions.

### Option C: One process for each area

| Dimension | Assessment |
|---|---|
| Complexity | High |
| Separation | The network controls it |
| Operation | Six containers |

- **Pros:** Each area can restart alone.
- **Cons:** One sync needs many network requests. Three containers need the Docker socket.

## Trade-off analysis

A sync needs a repository, the secrets, and Docker at the same time. Option C puts a network between them and gives no benefit in a homelab. Option B gives the same clear limits in the code, but the operation stays simple.

`auth` is a process because it protects the roles from `gateway`. There is no such reason for the modules of `reconciler`.

## Consequences

- The module `bff` does not exist.
- The test mocks of a module are in its own `tests/mocks` directory, because they use its internal types.
- `sqlc.yaml` and `.mockery.yaml` have one block for each module that needs it.
- The modules `nodes`, `secrets`, and `applications` share one Docker client, which `reconciler` makes. The function that maps Docker errors is in `nodes`. Phase 3 moves it to `pkg/docker`, because `secrets` is the second module that needs it.

## Action items

1. [x] Create `auth` and `gateway` (phase 1).
2. [x] Create `reconciler` and `nodes` (phase 2).
3. [ ] Create `secrets` (phase 3).
4. [x] Create `repositories`, then delete `bff` (phase 4).
5. [ ] Create `applications` (phase 5).
