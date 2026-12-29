# ADR-0002: Application manifest in git

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

Hive must know which Compose files to deploy. The list can be in the database of Hive or in git. The list also contains the sync policy of each application.

## Decision

One manifest, `hive.yaml`, lists all applications. An admin selects one source: a repository, a branch, and a path. Hive reads the manifest from the source.

- An application can use a different repository. The admin must register that repository first, because Hive must have its credentials.
- The manifest identifies a repository by its URL. A URL stays the same when an admin registers the repository again. A database ID does not.
- An unknown field or a duplicate name makes the full manifest invalid.
- If the manifest is not valid or not available, Hive keeps the last valid manifest.

The [architecture](../architecture.md#source-and-manifest) contains the format.

## Options considered

### Option A: Applications in the user interface

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Recovery after data loss | An admin creates each application again |
| Review of changes | None |

- **Pros:** It is easy for a new user. The Repositories screen already operates in this way.
- **Cons:** The list of applications is not in git, so git is not the full description of the cluster.

### Option B: One manifest in git (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Recovery after data loss | An admin sets the source, then Hive deploys all applications |
| Review of changes | Commits and pull requests |

- **Pros:** Git contains the applications and their policy. Hive needs no table for applications.
- **Cons:** A user must write a YAML file before the first deploy.

### Option C: Automatic discovery of Compose files

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Recovery after data loss | The same as Option B |
| Review of changes | The same as Option B |

- **Pros:** It needs no manifest.
- **Cons:** Hive can deploy a file that is only an example. There is no location for the sync policy.

## Trade-off analysis

Option A gives a faster start, but Option B gives a full GitOps flow and an easy recovery. An example manifest in the installation guide makes the start of Option B easier.

## Consequences

- The Applications screen shows applications but cannot create or change them.
- One incorrect line stops the changes for all applications. The applications continue to run, and the user interface shows the line with the error.
- Repositories and the source stay in the database, because the credentials cannot be in git.
- Review this decision if users ask for more than one source.

## Action items

1. [ ] Add the source setting and the manifest parser (phase 5).
2. [ ] Add an example manifest to the installation guide (phase 8).
