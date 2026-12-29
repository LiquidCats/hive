# Hive implementation plan

This plan builds the design in [architecture.md](architecture.md). Each phase is one branch and one pull request, and the application operates after each phase.

| Phase | Result | Depends on | State |
|---|---|---|---|
| 1. Auth and gateway | `auth` and `gateway` run | None | Complete |
| 2. Reconciler and nodes | `reconciler` runs and owns the nodes | 1 | Complete |
| 3. Secrets | An admin can set and delete secrets | 2 | Next |
| 4. Repositories | `reconciler` owns the repositories, and `bff` does not exist | 2 | Complete |
| 5. Source and manifest | Hive shows the applications from git | 4 | Planned |
| 6. Deploy | Hive deploys the applications | 3, 5 | Planned |
| 7. Status and drift | Hive corrects drift, and an admin can act | 6 | Planned |
| 8. Packaging | A user can install Hive | 7 | Planned |
| 9. Webhooks | A push starts a sync immediately | 8 | Planned |

Phases 1, 2, and 4 were one change on the branch `split-bff-into-services`. That change divided `bff` into modules and deleted it.

## Rules for all phases

- Create one module for each area. Obey the rules in [ADR-0007](adr/0007-one-module-for-each-area.md).
- Use the same layers in each new area: domain, ports, use cases, and adapters.
- A use case calls the interface `database.Querier`, which `sqlc` generates. Do not write a repository between them. The use case changes a row into a domain entity, and an SQL error into a domain error.
- If two or more queries must succeed together, use `Transactional`. In the callback, use only the querier that it receives. SQLite has one connection, so a different querier waits forever.
- If two modules need the same type, move it to `internal/kernel`.
- Create and wrap errors with `eris`.
- Add new ports to `.mockery.yaml`. Then run `make generate-mocks`.
- Change the `.proto` file before you change the code. Then run `make proto-lint`. If it is successful, run `make proto-generate`.
- Add the role of each new gRPC method to the function `Rules` of its module. A test in `tests/e2e` fails if a method has no role.
- Add `protovalidate` rules to the fields of each new request. If the web application needs a specific code, use a `cel` rule. Its `id` is the code, and its `message` is the text for the user.
- Give each domain error a gRPC status, a reason code, and a message for the user. Use `internal/kernel/rpcerr`.
- Before you merge, make sure that `go vet ./...`, `go test -race ./...`, and `make lint` are successful.

## Phase 1: Auth and gateway

**State:** Complete.

- `auth` owns passkeys, sessions, users, and roles. Its gRPC services are `AuthService` and `UserService`.
- `gateway` sends all requests with the prefix `/api` to the gRPC servers. [ADR-0006](adr/0006-http-api-with-grpc-gateway.md) contains the rules.
- `internal/kernel/identity` makes identity tokens, does their check, and contains the gRPC interceptor.
- The timeout of a request in `gateway` is 8 seconds. It is shorter than `GATEWAY_HTTP_WRITE_TIMEOUT`, which has a default of 10 seconds.
- If `auth` or `reconciler` does not answer, the HTTP response is 503.
- `docker-compose.yaml` contains no NATS server.

No release and no development database existed, so there was no transfer of data. The first user who registers becomes the owner.

## Phase 2: Reconciler and nodes

**State:** Complete.

- `reconciler` starts the modules `nodes` and `repositories` behind one gRPC server.
- Only the container of `reconciler` has the Docker socket.
- The interceptor does the role checks. The use cases do not repeat them.
- If Docker refuses a node change, the gRPC status is `Aborted` and the HTTP status is 409.

## Phase 3: Secrets

**Goal:** An admin can set, replace, and delete a secret. No database contains the value.

**Work**

1. Move the function that maps Docker errors from the module `nodes` to `pkg/docker`.
2. Create the module `secrets` with the use case and the Docker adapter. The labels of a Docker secret contain the name and the version.
3. Add the domain rules for the name (maximum 48 characters) and the value (maximum 32 KiB).
4. Create `protos/hive/v1/secrets.proto` with `SecretService` and the HTTP annotations for `/api/secrets`.
5. Add the three methods to the role list of `reconciler`. Each role can list secrets, but only an admin can set or delete them.
6. Write `web/src/features/secrets/SecretsScreen.vue`. Use the structure of the Repositories list and drawer.
7. Add the automatic removal of old versions. It deletes a version only if no service uses it and two newer versions exist.

**Details**

- The type for the value hides its content when code prints or logs it.
- Hive keeps the value exactly as the admin entered it. It does not remove a newline at the end.
- If a service uses a version of the secret, Hive refuses the removal before it deletes any version. Hive then shows the names of the services.
- The input field is empty when the admin opens a secret again, because Docker does not return the value.

**Tests**

- A test sets a known value. Then it makes sure that no log, reply, or error contains the value.
- Table tests make sure that Hive selects the newest version and deletes the correct versions.
- An authorization test makes sure that the role `user` cannot set or delete a secret.

**Exit criteria**

- `docker secret ls` shows `hive_<name>_v1`, and `_v2` after a second value.

## Phase 4: Repositories

**State:** Complete.

- The module `repositories` owns the git credentials, the encryption key, and its own SQLite file.
- The connection check has a timeout of 7 seconds. It is shorter than the timeout of a request, so a slow git server causes a correct error message.
- `cmd/bff`, `internal/modules/bff`, and `oapi-codegen` do not exist.

## Phase 5: Source and manifest

**Goal:** Hive reads the manifest and shows the applications. It does not deploy them.

**Work**

1. Create the module `applications` with the table `source`, which has a maximum of one row.
2. Refuse the removal of the repository that the source uses.
3. Add a shallow fetch to the module `repositories`. It writes the checkout to a work directory, which Hive can delete at any time.
4. Add the manifest parser with strict rules. An error shows the line number.
5. Add the sync cycle: read the commits, fetch the changed branches, and parse the manifest.
6. Add the setting `SYNC_INTERVAL`, with a default of three minutes.
7. Create `protos/hive/v1/applications.proto` with `SourceService` and `ApplicationService`. Add the methods to read and set the source, and to read the applications.
8. Add the source form to the Settings screen.
9. Add the list of applications to `ApplicationsScreen.vue`.

**Tests**

- Table tests give the parser valid files, unknown fields, duplicate names, and an unknown repository.
- A test makes sure that an invalid manifest does not replace the last valid manifest.
- A fetch test uses a local git repository.

**Exit criteria**

- After a push to the source branch, the next sync cycle changes the list.
- A commit with a YAML error shows the error, and the list stays.

## Phase 6: Deploy

**Goal:** Hive deploys the applications and updates them after a commit.

**Prototype**

Build a prototype before you start the other work of this phase:

1. Compile `github.com/docker/cli/cli/compose/loader` and `github.com/docker/cli/cli/compose/convert` with the `moby` versions of Hive.
2. Convert five real Compose files.
3. Compare the result with `docker stack deploy`.
4. If the prototype fails, stop the work of this phase. Then change [ADR-0004](adr/0004-deploy-with-docker-cli-packages.md).

**Work**

1. Add the outbound adapter `compose` to `applications`. It loads the file, refuses unsafe items, converts the file, and adds the labels.
2. Do a check of each path with `os.Root` before the loader opens a file.
3. Give the loader an empty environment.
4. Replace the references to secrets and configs. The module `secrets` gives the newest version. If a secret does not exist, set the status to `Blocked`.
5. Compare the hashes. Then create networks, configs, and services.
6. Keep the value of `ForceUpdate`. If the image reference did not change, also keep the image digest.
7. If a stack has the same name but no `hive.application` label, set the status to `Conflict`.
8. Add the table `sync_events`. Write an event when the status changes, and delete events that are older than 30 days.
9. Add the rollback rule from [ADR-0005](adr/0005-sync-and-prune-policy.md#rollback).
10. After a new secret value, start a sync of the applications that use the secret.
11. Delete old configs that no service uses.

**Details**

- An admin cannot start a sync until phase 7. Until then, Hive does not deploy an application with `sync.auto: false`.

**Tests**

- Safety tests give the loader `../` paths, absolute paths, symbolic links, relative bind mounts, file secrets, and `${REPOSITORIES_ENCRYPTION_KEY}`.
- Table tests for the comparison contain new, equal, changed, and removed services.
- A test makes sure that a second sync without a change makes no write to Docker.
- A test makes sure that Hive does not try a commit again after a rollback, also after a restart.
- An integration test in CI uses a swarm with one node. It does a deploy, an update, a new secret value, and a new config content.

**Exit criteria**

- A commit with a new image tag updates the service.
- A new secret value restarts only the services that use the secret.
- A restart of `reconciler` restarts no task.

## Phase 7: Status and drift

**Goal:** An admin can see the condition of each application and act on it.

**Work**

1. Calculate the health from the running and the desired number of tasks.
2. Find drift with the hash of the service after the last update. If `sync.auto` is `true`, correct the drift.
3. Add the list of sync requests in memory. Then add the sync method.
4. Add the methods for adoption, prune, and removal. The user interface asks for a confirmation and shows the names of the services.
5. Add the automatic prune for applications with `sync.prune: true`.
6. Add a method that reads the sync history from `sync_events`.
7. Complete the Applications screen: status, health, commit, reason, services, history, and actions.

**Tests**

- Tests make sure that each action operates only in the correct status. For example, the removal operates only for `Orphaned`.
- A test makes sure that ten requests cause one sync.
- An integration test changes the number of replicas manually. Then it makes sure that Hive restores the value.
- An integration test removes an application. Then it makes sure that its volumes and secrets stay.

**Exit criteria**

- An application that is no longer in the manifest continues to run until an admin removes it.
- An admin can adopt a stack without a restart of its tasks, if the task template is the same.

## Phase 8: Packaging

**Goal:** A user can install Hive on a swarm with one stack file.

**Work**

1. Embed `web/dist` in `gateway`.
2. Create one production image with the three binaries, for `amd64` and `arm64`. The command selects the process.
3. Create the stack file `deploy/stack.yaml` with these properties:
   - `reconciler` has one replica on a manager node. An update stops the old task before it starts the new task.
   - A node label keeps `auth` and `reconciler` on the node that has their volume.
   - `gateway` has no volume and can run on each node.
   - The overlay network is encrypted. Only `gateway` has a published port.
   - `REPOSITORIES_ENCRYPTION_KEY` and the private key for identity tokens are Docker secrets.
4. Set the IP address extractor for the rate limit. Without it, all users behind the reverse proxy share one limit.
5. Refuse an application that has the name of the Hive stack.
6. Add a release workflow to `.github/workflows`.
7. Write the installation guide. Include these items:
   - An example manifest
   - The commands that make the keys for identity tokens
   - Time synchronization of the nodes
   - `SSH_KNOWN_HOSTS` for SSH repositories
8. Write the backup guide. Include the manual recovery of secret values.

**Exit criteria**

- On a new swarm, a user can install Hive and deploy an application with only the installation guide.
- If the volumes of Hive are lost, a user can restore the operation with only the backup guide.

## Phase 9: Webhooks

**Goal:** A push starts a sync immediately. The sync cycle stays as the reliable method.

**Work**

1. Add a gRPC method to `reconciler` that receives the original message and its signature. Its role in the list is `public`.
2. Add the route to `gateway`. `gateway` does not change the message.
3. In `reconciler`, make sure that the HMAC signature of GitHub or Gitea is correct before you read the message.
4. Select the applications with the repository URL from the message. Ignore the other content of the message.
5. Start a sync of each of these applications. This sync does not try a failed commit again.

**Exit criteria**

- A request with an incorrect signature gets the response 401 and causes no sync.

## Risks

| Risk | Effect | Reaction |
|---|---|---|
| The `docker/cli` packages do not agree with the `moby` versions | Phase 6 cannot start as planned | The prototype comes first. ADR-0004 contains the alternative. |
| Docker changes a specification after an update | Hive finds drift that is not real, and updates in a loop | Compare with the specification that Docker returned, not with the specification from git. |
| A secret value goes into a log | The value is exposed | The hidden type, the test in phase 3, and no log of gRPC messages |
| A sync deletes data | The user loses data | No automatic removal of applications, and no removal of volumes |
| Phases 1 and 2 change many files but show no new feature | The work becomes too large | Each phase moves only one or two areas, and `bff` operates until phase 4. |
| A new gRPC method has no role | A user gets access to data of an admin | The interceptor refuses the method, and a test finds it. |
| The clocks of the nodes are different | Hive refuses correct requests | The interceptor accepts 30 seconds. The installation guide contains time synchronization. |
