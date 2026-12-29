# ADR-0004: Deploy with the packages of the Docker CLI

- **Status:** Proposed. The prototype in phase 6 must be successful before the status becomes Accepted.
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

`reconciler` must change a Compose file into Swarm services. It must also change secret and config references, add labels, and find drift. For these tasks, it must have the service specification before the deploy.

Hive already uses `github.com/moby/moby/client` for the Swarm API.

## Decision

`reconciler` uses two public packages of `github.com/docker/cli`:

- `cli/compose/loader` parses the Compose file.
- `cli/compose/convert` makes the Swarm specifications.

Hive then changes the specifications and applies them with `moby/moby/client`. The Hive image does not contain the Docker CLI.

In version 29.10.2, the two packages are public. `convert` uses the same `moby/moby` types as Hive. We did not compile the packages with Hive, so a prototype must show that the versions agree.

## Options considered

### Option A: Run `docker stack deploy`

| Dimension | Assessment |
|---|---|
| Complexity | Low at the start, high for drift |
| Compatibility | Full |
| Image size | Larger, because it contains the Docker CLI |
| Control of the specification | None |

- **Pros:** Docker maintains the full deploy procedure.
- **Cons:** The command does not show the specification, so drift is difficult to find. Hive must parse text to find the cause of an error.

### Option B: Packages of the Docker CLI (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Compatibility | The same parser as `docker stack deploy` |
| Image size | Small |
| Control of the specification | Full |

- **Pros:** Hive can compare, change, and apply each service. Errors have types.
- **Cons:** The packages are part of a CLI and have no promise of a stable API. Hive must contain its own procedure to apply the specifications.

### Option C: `compose-go` and a new converter

| Dimension | Assessment |
|---|---|
| Complexity | High |
| Compatibility | A newer Compose format, but a different result from `docker stack deploy` |
| Image size | Small |
| Control of the specification | Full |

- **Pros:** The library has an API for other programs.
- **Cons:** Hive must contain and maintain the conversion to Swarm.

## Trade-off analysis

Drift correction and secret versions need control of the specification. This removes Option A. Option C gives the same control, but the converter is a large quantity of code. Option B uses the converter that Docker already maintains.

The risk of Option B is an incompatible change in the packages. One adapter, `internal/adapter/outbound/compose`, contains all calls to them. Thus, a change affects only one directory.

## Consequences

- The Compose format is the same as the format of `docker stack deploy`. Newer features of `docker compose`, for example `include`, are not available.
- Hive must copy some behavior of `docker stack deploy`. It must keep the value of `ForceUpdate`, and it must keep the image digest when the image reference did not change.
- The versions of `docker/cli` and `moby/moby` must change together.
- If the prototype fails, use Option A for the deploy, and make a new decision about drift.

## Action items

1. [ ] Build the prototype as the first step of phase 6.
2. [ ] Change the status of this ADR after the prototype.
3. [ ] Put `docker/cli` and `moby/moby` in one Dependabot group (phase 6).
