# ADR-0008: Signed identity tokens

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

`gateway` receives all requests from the network. `auth` knows the user, and `reconciler` does the dangerous work. `reconciler` must know the user and the role, but it must not trust `gateway` for this information.

The HTTP method is not sufficient to find the necessary role. For example, `GET /nodes/join` returns the join tokens of the swarm, and only an admin can read them.

## Decision

`auth` signs an identity token for each API request. The process that owns the data does the check of the token and of the role.

1. The browser sends the session cookie to `gateway`.
2. `gateway` calls `AuthService.Authenticate` with the value of the cookie.
3. `auth` finds the session and returns an identity token.
4. `gateway` sends the gRPC request with the identity token in the metadata.
5. The gRPC server makes sure that the token is valid and that the role is sufficient.

The identity token is a JWT with these properties:

| Property | Value |
|---|---|
| Signature | Ed25519 (`EdDSA`). The server refuses all other algorithms. |
| Content | User ID, role, issuer, audience, and expiration time |
| Lifetime | 60 seconds |
| Private key | Only in `auth` |
| Public key | In the configuration of `reconciler`. `auth` calculates it from the private key. |

One gRPC interceptor in `internal/kernel/identity` does both checks. `auth` and `reconciler` use the same code.

- Each process has a list with the necessary role for each of its gRPC methods. The interceptor refuses a method that is not in the list.
- The value `public` in the list is for a method that needs no token: the four methods for passkeys, `Logout`, and `Authenticate`.
- If a session is not valid, `gateway` sends the request without a token. The server then refuses it, unless the method is `public`. As a result, `gateway` has no list of methods.
- The interceptor accepts exactly one token. It refuses a request with no token or with more than one token.
- `gateway` does not store identity tokens. It gets a new token for each API request, so a disabled user loses access immediately.

## Options considered

### Option A: `gateway` does the role check

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Trust in `gateway` | Full |
| Calls for each request | One to `auth`, one to `reconciler` |

- **Pros:** There is no key. One list contains all roles.
- **Cons:** An attacker who controls `gateway` is an admin.

### Option B: `reconciler` asks `auth` about each request

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Trust in `gateway` | It has the session values of active users |
| Calls for each request | One to `reconciler`, one to `auth` |

- **Pros:** There is no key.
- **Cons:** The session value goes to `reconciler`, which does not need it. `reconciler` depends on `auth`.

### Option C: Signed identity tokens (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Trust in `gateway` | It has the session values and the tokens of active users |
| Calls for each request | One to `auth`, one to `reconciler` |

- **Pros:** `gateway` cannot make a token or change a role. `reconciler` does not call `auth`.
- **Cons:** There is a key to operate. The clocks of the nodes must agree.

## Trade-off analysis

Option A makes the process `auth` almost useless as a protection. Option B and Option C give a similar protection. Option C keeps the dependencies in one direction, and `reconciler` never sees a session value.

An attacker who controls `gateway` can still use a session or a token that goes through it. The protection is that the attacker cannot become a different user without a request from that user.

## Consequences

- An attacker who controls `auth` can make a token for each role. `auth` is as important as `reconciler`.
- The interceptor accepts a clock difference of 30 seconds. The nodes of the swarm must use time synchronization.
- To change the key, an admin replaces the two keys and restarts `auth` and `reconciler`. The sessions stay valid.
- A shared token between the processes is not necessary, because an identity token already protects each method that is not `public`.

## Action items

1. [x] Add the identity token, the interceptor, and the role list of `auth` (phase 1).
2. [x] Add the role list of `reconciler` (phase 2).
3. [x] Add a test that each gRPC method is in a role list (phase 1).
4. [ ] Describe how to make and replace the keys (phase 8).
