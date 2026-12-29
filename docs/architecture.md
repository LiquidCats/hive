# Hive architecture

Hive is a lightweight GitOps tool for Docker Swarm in a homelab. You keep Compose files in git, and Hive keeps the swarm equal to git.

This document describes the target design. The table shows which parts exist on 2026-12-29.

| Part | State |
|---|---|
| `gateway`, `auth`, and `reconciler` | Exist |
| Sign-in with passkeys, sessions, users, and roles | Exists in the module `auth` |
| Git repositories with encrypted credentials | Exists in the module `repositories` |
| Swarm nodes | Exists in the module `nodes` |
| Secrets screen and Applications screen | Empty pages |
| Source, applications, and secrets | Planned |
| Production image and stack file | Planned. `gateway` does not serve the web application yet. |

Related documents:

- [Implementation plan](implementation-plan.md)
- [ADR-0001: Three processes with gRPC](adr/0001-three-processes-with-grpc.md)
- [ADR-0002: Application manifest in git](adr/0002-application-manifest-in-git.md)
- [ADR-0003: Secret values only in Docker](adr/0003-secret-values-only-in-docker.md)
- [ADR-0004: Deploy with the packages of the Docker CLI](adr/0004-deploy-with-docker-cli-packages.md)
- [ADR-0005: Sync and prune policy](adr/0005-sync-and-prune-policy.md)
- [ADR-0006: HTTP API with grpc-gateway](adr/0006-http-api-with-grpc-gateway.md)
- [ADR-0007: One module for each area](adr/0007-one-module-for-each-area.md)
- [ADR-0008: Signed identity tokens](adr/0008-signed-identity-tokens.md)

## Goals

- One git commit is sufficient to change an application.
- Hive corrects manual changes to the services that it owns.
- Hive never deletes a volume. By default, it deletes an application or a service only after a decision by an admin.
- The value of a secret is never in git, in a database, or in a log.
- A small homelab can run Hive. Hive has three containers and no external database.

## Not in the first release

- Credentials for private image registries
- Automatic updates of image tags
- Encrypted secrets in git (SOPS)
- More than one swarm
- High availability of Hive
- A Hive that deploys itself

## Terms

| Term | Meaning |
|---|---|
| Repository | A git repository that an admin registered in Hive, with its credentials |
| Source | The one repository, branch, and path that contain the manifest |
| Manifest | The file that lists the applications. Its default path is `hive.yaml`. |
| Application | One Compose file that Hive deploys as one Swarm stack |
| Sync | One run that makes an application in the swarm equal to git |
| Sync cycle | One run of the loop in `reconciler`. It reads git and does a sync of each application that needs one. |
| Drift | A difference between the swarm and git that a manual change caused |
| Service | A Swarm service. This document always writes "gRPC service" for the other meaning. |
| Prune | The removal of services that are no longer in git |
| Secret | A named value that an admin sets in Hive and that Docker stores |
| Session | The state after sign-in. The browser keeps its value in a cookie. |
| Identity token | A signed text that contains a user and a role. It is valid for 60 seconds. |

## Processes and modules

Hive has three processes. Each process contains modules, and each module has one area of responsibility.

```mermaid
flowchart LR
    admin([Admin browser]) -->|HTTPS| proxy[TLS reverse proxy]
    proxy --> gw
    subgraph gwp[Process gateway]
        gw[gateway<br/>routes, web app]
    end
    subgraph authp[Process auth]
        auth[auth<br/>passkeys, sessions,<br/>users, roles]
    end
    subgraph recp[Process reconciler]
        srv[reconciler<br/>gRPC server]
        nodes[nodes]
        repos[repositories]
        secrets[secrets]
        apps[applications<br/>source, manifest, sync]
        srv --> nodes
        srv --> repos
        srv --> secrets
        srv --> apps
        apps --> repos
        apps --> secrets
    end
    gw -->|gRPC: sign-in, identity, users| auth
    gw -->|gRPC with identity token| srv
    repos -->|fetch| git[(Git server)]
    nodes --> docker[Swarm manager]
    secrets --> docker
    apps -->|Docker socket| docker
```

### Process gateway

`gateway` receives all requests from the browser. It sends API requests to the correct process, and it serves the files of the web application. It also does the cross-origin check and the rate limit.

`gateway` stores no data. It has no Docker socket, no git credentials, and no key. It makes no decision about roles.

### Process auth

`auth` owns passkeys, sessions, users, and roles. It makes the session cookie, and `gateway` sends the cookie to the browser without a change.

For each API request, `auth` changes the session value into an identity token. Only `auth` has the private key for these tokens.

### Process reconciler

`reconciler` owns git, Docker, and the sync. It is the only process with the Docker socket. It runs with one replica on a manager node, because Swarm accepts changes only from a manager.

`reconciler` does not need `gateway` or `auth` to do a sync. If one of them stops, the applications continue to obey git.

[ADR-0007](adr/0007-one-module-for-each-area.md) contains the rules for modules and their dependencies.

## Identity and roles

```mermaid
sequenceDiagram
    actor U as Browser
    participant G as gateway
    participant A as auth
    participant R as reconciler
    U->>G: GET /api/nodes with the session cookie
    G->>A: AuthService.Authenticate(session value)
    A-->>G: Identity token (user, role, 60 seconds)
    G->>R: NodeService.ListNodes with the identity token
    R->>R: Check the signature, the time, and the role
    R-->>G: Nodes
    G-->>U: JSON
```

| Role | Permission |
|---|---|
| `user` | Read, but not the join information of the swarm |
| `admin` | Read and write, but not the management of users |
| `owner` | All methods. The first user is the owner. |

`auth` and `reconciler` each have a list with the necessary role for each of their gRPC methods. They refuse a method that is not in the list. [ADR-0008](adr/0008-signed-identity-tokens.md) contains the rules for the tokens.

## Data ownership

Each item of data has one owner. A module that stores data has its own SQLite file.

| Data | Owner | Location |
|---|---|---|
| Users, credentials, sessions | Module `auth` | SQLite of `auth` |
| Repositories and their encrypted credentials | Module `repositories` | SQLite of `repositories` |
| Source | Module `applications` | SQLite of `applications` |
| Applications | git | Manifest |
| Secret values, names, and versions | Docker | Swarm secrets and their labels |
| Commit of each deployed application | Docker | Service labels |
| Application status | Module `applications` | Memory. The first sync cycle after a start builds it again. |
| Sync history | Module `applications` | Table `sync_events` in SQLite of `applications`. Hive deletes events after 30 days. |

There is no table for applications, secrets, or status. A second copy of this data can become different from git or Docker.

## gRPC between the processes

`gateway` is the only client. `auth` and `reconciler` are servers, and they do not call each other. The contracts are in `protos/hive/v1`, with one file for each area.

| gRPC service | Process | Use |
|---|---|---|
| `AuthService` | `auth` | Sign in, read the session, sign out, and change a session value into an identity token |
| `UserService` | `auth` | List users, enable or disable them, and set their roles |
| `NodeService` | `reconciler` | List and change nodes, and get the join information |
| `RepositoryService` | `reconciler` | Register, change, and delete repositories |
| `SourceService` | `reconciler` | Read and set the source |
| `SecretService` | `reconciler` | List, set, and delete secrets |
| `ApplicationService` | `reconciler` | Read the status and the history. Start a sync, an adoption, a prune, or a removal. |

- A sync request puts the application in a list in memory and returns immediately. Ten requests for one application cause one sync.
- A restart loses this list. The first sync cycle after the start includes all applications, so only a delay occurs.
- An error contains a gRPC status, a stable reason code, and a message for the user. `gateway` changes them into the current JSON body, which contains `code` and `message`.
- Each request contains an identity token, except a request to a method that is `public`.
- A session value is only in the metadata of a request to `auth`. It is never in a message.

> **CAUTION:** Do not log request messages, and do not set `GRPC_BINARY_LOG_FILTER` in production. The messages contain secret values, session values, and git credentials.

## Source and manifest

An admin registers the repositories, then selects the source: a repository, a branch, and a path. The default path is `hive.yaml`.

```yaml
version: 1
applications:
  # Uses the source repository and the source branch.
  - name: traefik
    path: stacks/traefik/compose.yaml

  # Uses a different repository.
  - name: immich
    repository: https://git.example.com/me/immich.git
    branch: main
    path: compose.yaml
    sync:
      auto: true
      prune: false
```

| Field | Necessary | Default | Rule |
|---|---|---|---|
| `version` | Yes | None | The value is `1`. |
| `applications[].name` | Yes | None | The name is unique and contains only lowercase letters, digits, `-`, and `_`. It is also the name of the Swarm stack. |
| `applications[].path` | Yes | None | The path is relative to the root of the repository. |
| `applications[].repository` | No | Source repository | The URL is equal to the URL of a registered repository. |
| `applications[].branch` | No | Source branch | If you set `repository`, you must also set `branch`. |
| `applications[].sync.auto` | No | `true` | If the value is `false`, an admin starts each sync. |
| `applications[].sync.prune` | No | `false` | If the value is `true`, Hive deletes services that are not in the Compose file. |

An unknown field is an error. As a result, a spelling mistake cannot silently change the policy.

## Compose files

Hive accepts the same format as `docker stack deploy`. Hive shows a warning for each property that Swarm ignores, for example `build`.

Hive refuses a Compose file if it contains one of these items:

- A path outside the checkout, for example in `env_file` or `configs.file`. This rule also applies to the target of a symbolic link.
- A bind mount with a relative path. The checkout is not on the node that runs the task.
- A secret with a `file` or an `environment` value. Secrets must use `external: true`.

Variables in a Compose file do not get values from the environment of `reconciler`, because that environment contains the encryption key. Use default values in the file: `${TAG:-1.2.3}`.

Hive does not create external networks. An admin creates them before the first sync.

## Sync

`reconciler` starts a sync cycle every three minutes, at its start, and when it gets a sync request. It does one sync at a time.

```mermaid
sequenceDiagram
    participant R as reconciler
    participant G as Git server
    participant D as Swarm manager
    R->>G: Read the commit of each branch
    opt The commit changed
        R->>G: Shallow fetch
    end
    R->>R: Parse the manifest and the Compose files
    R->>D: List services, secrets, and configs
    R->>R: Replace secret and config names, then compare
    opt There is a difference and auto is true
        R->>D: Create networks and configs
        R->>D: Create or update services
    end
    opt The status changed
        R->>R: Write an event to the sync history
    end
```

Hive adds these labels to each service. They are labels of the service and not of the container, so a new commit label does not restart the tasks.

| Label | Value |
|---|---|
| `com.docker.stack.namespace` | The application name. `docker stack ls` also shows the application. |
| `com.docker.stack.image` | The image reference from the Compose file |
| `hive.application` | The application name. This label shows that Hive owns the service. |
| `hive.commit` | The git commit of the last sync |
| `hive.spec-hash` | The hash of the specification that Hive made from git, without the commit label |

**A change in git.** Hive calculates the hash of the new specification and compares it with `hive.spec-hash`.

**Drift.** After each update, Hive reads the service again and keeps a hash of the result in memory. If a later hash is different, a manual change occurred.

After a restart, this memory is empty. If `sync.auto` is `true`, Hive applies each specification one time, and Swarm does not restart the tasks if the task template did not change. If `sync.auto` is `false`, Hive cannot find a manual change that occurred before the restart.

**Images.** Hive gets a new image digest only when the image reference in git changes. As a result, a restart of Hive cannot download a new `latest` image.

**Configs.** A Swarm config cannot change. Hive adds a hash of the content to the config name and changes the reference in the service. A new content makes a new config, and Hive deletes old configs that no service uses.

**Errors in the middle.** A sync is not a transaction. If one step fails, the completed steps stay, and the next cycle continues from the real state.

## Application status

Sync status and health are two different values.

| Sync status | Meaning | Next action |
|---|---|---|
| `Synced` | The swarm is equal to git. | None |
| `OutOfSync` | `sync.auto` is `false` and there is a difference. This status also occurs when a service waits for a prune. | An admin starts a sync or a prune. |
| `Syncing` | A sync is in progress. | None |
| `Blocked` | A secret does not exist in Hive or in Docker. | An admin sets the secret. |
| `Conflict` | A stack with this name exists, but Hive does not own it. | An admin selects "Adopt". |
| `Failed` | The file is not valid, Docker refused it, or Swarm rolled back the update. | Correct the file in git, or start a sync to try again. |
| `Orphaned` | Hive owns the stack, but the application is not in the manifest. | An admin removes the application. |

| Health | Meaning |
|---|---|
| `Healthy` | Each service runs the desired number of tasks. |
| `Progressing` | A service update is in progress. |
| `Degraded` | A service runs fewer tasks than desired. |

## Secrets

The value of a secret goes through Hive one time. Docker is the only system that stores it.

```mermaid
sequenceDiagram
    actor A as Admin
    participant B as gateway
    participant R as reconciler
    participant D as Swarm manager
    A->>B: PUT /api/secrets/db_password
    Note over B: Gets an identity token from auth
    B->>R: SecretService.SetSecret with the identity token
    R->>R: Check the token and the role
    R->>D: Create secret hive_db_password_v4
    R-->>B: Name and version, no value
    B-->>A: Version 4
    R->>R: Start a sync of the applications that use it
```

A Compose file uses the logical name and contains no Hive syntax:

```yaml
services:
  db:
    image: postgres:18
    environment:
      POSTGRES_PASSWORD_FILE: /run/secrets/db_password
    secrets: [db_password]
secrets:
  db_password:
    external: true
```

- A Docker secret cannot change. Each new value makes a new secret with the name `hive_<name>_v<version>`.
- The labels `hive.secret.name` and `hive.secret.version` identify the secret. Hive finds the newest version with these labels.
- During a sync, Hive replaces the reference with the newest version. The file name in the container stays `/run/secrets/db_password`.
- If no Hive secret has the name, Hive uses a Docker secret with that exact name. If this secret also does not exist, the status is `Blocked`.
- Hive keeps the two newest versions, so that a rollback can use the previous value. It deletes older versions that no service uses.
- A new value changes only the file in the container. Some applications, for example PostgreSQL, read the password only at the first start. Change the password in the application also.
- Secrets are global. Each application can use each secret.
- A logical name has a maximum of 48 characters, because Docker accepts a maximum of 64 for the full name.
- A value has a maximum of 32 KiB, because the API of `gateway` accepts a maximum of 64 KiB for each request.

## API

All paths have the prefix `/api`. grpc-gateway makes all endpoints from the `.proto` files. [ADR-0006](adr/0006-http-api-with-grpc-gateway.md) contains the rules for the JSON format and for sign-in.

The files in `protos/hive/v1` show the endpoints that exist. This table shows the planned endpoints:

| Endpoint | Use |
|---|---|
| `GET /source`, `PUT /source` | Read or set the source |
| `GET /applications`, `GET /applications/{name}` | Status, health, commit, services, and the reason for a failure |
| `GET /applications/{name}/events` | Sync history |
| `POST /applications/{name}/sync` | Start a sync. It also tries a failed commit again. |
| `POST /applications/{name}/adopt` | Take ownership of a stack that exists |
| `POST /applications/{name}/prune` | Delete services that are not in git |
| `DELETE /applications/{name}` | Remove an application with the status `Orphaned` |
| `GET /secrets` | Names, versions, dates, and the applications that use each secret |
| `PUT /secrets/{name}` | Set a new value |
| `DELETE /secrets/{name}` | Delete a secret that no service uses |

The user interface reads the application status every five seconds while the screen is open.

## Security

### Trust limits

- **Write access to a deployed repository is equal to root access on the cluster.** A Compose file can mount the Docker socket or a host directory. Protect the branches that Hive uses.
- **An admin of Hive has the same power**, because an admin can change the source.
- **The three processes reduce the risk but do not remove it.** An attacker who controls `gateway` cannot make an identity token, read the stored git credentials, or call Docker directly. But this attacker can use the session of each user who sends a request, and can read a secret value while an admin sets it.
- **An attacker who controls `auth` can become an admin**, because `auth` has the private key.
- **Each application can use each secret.** Do not deploy a repository that you do not trust.

### Protection

| Item | Protection |
|---|---|
| Secret value in transit | TLS from the browser to the proxy. An encrypted overlay network between the processes. |
| Stored secret value | The Raft log of Swarm, which Docker encrypts. The key is on the manager, unless you use the autolock function of Swarm. |
| Stored git credentials | AES-256-GCM with `REPOSITORIES_ENCRYPTION_KEY` |
| gRPC servers of `auth` and `reconciler` | An identity token, a role list, no published port, and a network that only Hive uses |
| Private key for identity tokens | A Docker secret that only `auth` can read |
| Docker socket | Mounted only in `reconciler` |
| Files of `reconciler` | The path rules in [Compose files](#compose-files) |
| Browser requests | The session cookie, the cross-origin check, and the rate limit |

Passkeys operate only on HTTPS or on `localhost`. A homelab must have a TLS reverse proxy in front of `gateway`.

## Failure behavior

| Failure | Result |
|---|---|
| The git server is not available | The applications continue to run. Hive uses the last commit that it read, and shows the error. |
| The manifest is not valid | Hive keeps the last valid manifest and removes nothing. After a restart, Hive waits for a valid manifest. |
| `gateway` stops | The user interface is not available. The sync continues. |
| `auth` stops | The user interface is not available, also for users with a session. The sync continues. |
| The clocks of two nodes are different by more than 30 seconds | `reconciler` can refuse correct requests with the status 401. The sync continues. |
| `reconciler` stops | The applications continue to run. The user interface cannot show or change the swarm. Hive corrects nothing until `reconciler` starts again. |
| Swarm rolls back an update | The status is `Failed`. Hive does not try the same commit again. |
| The volume of `auth` is lost | The first user who registers becomes the owner. All other users must register again. |
| The volume of `reconciler` is lost | An admin registers the repositories and the source again. The applications continue to run. The sync history is lost. |
| The swarm is lost | Hive deploys all applications again from git. An admin must enter all secret values again, because Docker never returns them. |

## Backup

| Data | Backup |
|---|---|
| Applications | git |
| SQLite files and `REPOSITORIES_ENCRYPTION_KEY` | Copy the files of `auth`, `repositories`, and `applications` to a safe location. Without the key, the git credentials are lost. |
| Secret values | A password manager. Hive cannot export them. |
| Keys for identity tokens | A backup is not necessary. An admin can make new keys at any time. |

## Configuration

Each process reads its configuration from environment variables. The file `docker-compose.yaml` contains an example for development.

| Variable | Process | Value |
|---|---|---|
| `GATEWAY_HTTP_PORT` | `gateway` | Port of the HTTP server. The default is `8080`. |
| `GATEWAY_AUTH_ADDR`, `GATEWAY_RECONCILER_ADDR` | `gateway` | Host and port of the gRPC servers |
| `GATEWAY_TRUSTED_ORIGINS` | `gateway` | Origins of the web application, with a comma between them |
| `AUTH_RP_ID`, `AUTH_RP_ORIGINS`, `AUTH_RP_DISPLAY_NAME` | `auth` | Domain, origins, and name for passkeys |
| `AUTH_SESSION_TTL` | `auth` | Lifetime of a session. The default is `24h`. |
| `AUTH_IDENTITY_PRIVATE_KEY` | `auth` | Ed25519 seed of 32 bytes, in base64 |
| `RECONCILER_IDENTITY_PUBLIC_KEY` | `reconciler` | Public key for the same seed, in base64 |
| `REPOSITORIES_ENCRYPTION_KEY` | `reconciler` | AES key of 32 bytes, in base64 |
| `AUTH_GRPC_PORT`, `RECONCILER_GRPC_PORT` | `auth`, `reconciler` | Port of the gRPC server. The default is `50051`. |
| `DB_PATH` | `auth`, `reconciler` | Path of the SQLite file. Use a different file for each process. |

## Code structure

The modules `auth`, `nodes`, `repositories`, `secrets`, and `applications` have the same layers. The diagram shows the layers one time, for `applications`.

```text
cmd/
  gateway/main.go
  auth/main.go
  reconciler/main.go
protos/hive/v1/                 one .proto file for each area
pkg/grpc/                       generated code
pkg/docker/                     Docker errors that three modules share (planned)
internal/kernel/identity/       identity token, role check, gRPC interceptor
internal/kernel/rpcerr/         errors with a reason code and a message
internal/kernel/validation/     check of each request against the rules in the .proto files
internal/kernel/paging/         pages of a list
internal/modules/
  gateway/                      HTTP server, grpc-gateway, web application
  auth/                         passkeys, sessions, users
  reconciler/                   gRPC server, start of the modules
  nodes/                        Swarm nodes
  repositories/                 repositories, encryption, git
  secrets/
  applications/
    module.go                            public functions of the module
    migrations/
    queries/
    internal/configs/
    internal/core/domain/                manifest, application, status
    internal/core/app/ports/
    internal/core/app/usecase/           sync, status, source
    internal/adapter/inbound/server/     gRPC methods
    internal/adapter/outbound/compose/   Compose file to service specification
    internal/adapter/outbound/docker/    services, networks, and configs
    internal/adapter/outbound/database/  queries that sqlc generates
    tests/mocks/                         generated mocks
```

The modules `secrets` and `applications` are planned. The [implementation plan](implementation-plan.md) shows the sequence.
