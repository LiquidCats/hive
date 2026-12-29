# ADR-0006: HTTP API with grpc-gateway

- **Status:** Accepted
- **Date:** 2026-12-29
- **Deciders:** Project owner

## Context

The web application uses an HTTP API with JSON. The processes `auth` and `reconciler` have gRPC APIs. Without a generator, each endpoint has an OpenAPI definition, a protobuf definition, a handler, and code that copies the fields.

Sign-in is different. Passkeys use the JSON format of WebAuthn, and a session uses a cookie.

## Decision

`gateway` uses grpc-gateway for all routes, and sign-in is also a gRPC service. All routes have the prefix `/api`.

| Route | gRPC server |
|---|---|
| Sign-in, session, logout, and users | `auth` |
| Nodes, repositories, source, secrets, and applications | `reconciler` |

The `.proto` files are the only contract. These rules keep the API compatible:

- **Errors.** A service returns a gRPC status with a reason and a message. A custom error handler changes them into the JSON body, which contains `code` and `message`. If an error has no reason, its text goes only to the log.
- **Validation.** The `.proto` files contain `protovalidate` rules for each field of a request. An interceptor in `auth` and `reconciler` does the check after the role check, and before the method runs. The error never contains the refused value. The domain keeps the rules that use more than one field, for example the credentials for a URL.
- **Numbers.** Contracts use `double` for large numbers, for example the memory of a node. The reason is that grpc-gateway writes `int64` as a string. The web application needs a number.
- **Fixed values.** Roles and states are strings, for example `manager`. A protobuf enumeration changes the text to `NODE_ROLE_MANAGER`.
- **Empty replies.** A method without a result returns `{}` with the status 200. The web application accepts this.

Sign-in needs two more rules:

- **WebAuthn data.** The messages contain a `google.protobuf.Struct`. The options `body` and `response_body` make it the full JSON body, so the browser gets the usual WebAuthn format.
- **Session value.** It is never in a message, because a message can become a JSON body. `gateway` sends the value of the cookie to `auth` in the metadata `x-hive-session`. `auth` makes the cookie and returns it in the metadata `set-cookie`. This is the only metadata that `gateway` sends to the browser.

`gateway` sends no header of the browser to a gRPC server.

`gateway` also does the cross-origin check and the rate limit, and it serves the files of the web application.

## Options considered

### Option A: OpenAPI and handlers in `gateway`

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Contracts for each endpoint | Two |
| Control of the HTTP API | Full |

- **Pros:** The project used this method before. Cookies and special formats are easy.
- **Cons:** Each new endpoint needs two contracts and code between them.

### Option B: grpc-gateway for all endpoints (selected)

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Contracts for each endpoint | One |
| Control of the HTTP API | Limited |

- **Pros:** There is one method for all endpoints, and `auth` has one server.
- **Cons:** Cookies and the WebAuthn format need the two rules for sign-in. The contract does not describe the fields of the WebAuthn data.

### Option C: grpc-gateway, but a reverse proxy for sign-in

| Dimension | Assessment |
|---|---|
| Complexity | Medium |
| Contracts for each endpoint | One, but none for sign-in |
| Control of the HTTP API | Full where it is necessary |

- **Pros:** The HTTP handlers for sign-in can use cookies directly.
- **Cons:** `auth` has two servers, one for HTTP and one for gRPC. `gateway` has two types of routes.

## Trade-off analysis

An earlier version of this decision selected Option C. The reason was that `gateway` must know the rules for sessions in Option B. This is not correct if `auth` makes the full cookie and sends it as metadata.

With Option B, `gateway` knows only the name of the cookie. The lifetime and the protection of the cookie stay in `auth`.

## Consequences

- A new endpoint needs a `.proto` change, a role, a use case, and a method in the gRPC adapter.
- Replies that had the status 201 or 204 now have the status 200.
- `oapi-codegen`, `api.yaml`, and `gen.go` do not exist.
- Each module changes its domain errors into a gRPC status with a reason code and a message for the user.

## Action items

1. [x] Add grpc-gateway and the error handler (phase 1).
2. [x] Remove `oapi-codegen` (phase 4).
