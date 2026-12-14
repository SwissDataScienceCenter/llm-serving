# Management dashboard

A small server-rendered web dashboard for managing LLM-serving API keys. It is
a Node.js/Express service that talks to the extension service's gRPC management
API and authenticates users via authentik (OIDC Authorization Code + PKCE).

## Architecture

```
browser ──(session cookie)──▶ management-dashboard (Node/Express)
                                  │  nice-grpc client (Authorization: Bearer)
                                  ▼
                    extension-service gRPC (:9002)
```

- **Browser** holds only an opaque `HttpOnly` session cookie. No OAuth tokens
  ever reach the browser.
- **Node server** holds the OIDC access + refresh tokens in memory, keyed by the
  session id. It performs the OIDC code exchange and silent refresh.
- The dashboard renders the page **server-side** (EJS). Mutations (create key,
  revoke key) are plain HTML form POSTs that redirect back to the dashboard
  (POST/Redirect/GET).

## Configuration

All via environment variables (see `src/config.ts` for defaults):

| Variable                    | Required  | Description                                                                                                                     |
| --------------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `PORT`                      | no (8080) | HTTP listen port                                                                                                                |
| `GRPC_ADDRESS`              | yes       | extension service gRPC endpoint, e.g. `my-envoy-extension-service:9002`                                                         |
| `OIDC_ISSUER`               | yes       | authentik issuer URL (discovery); scheme defaults to `https://`, and a provider path (e.g. `/application/o/vllm/`) is preserved |
| `OIDC_CLIENT_ID`            | yes       | OIDC client id                                                                                                                  |
| `OIDC_CLIENT_SECRET`        | no        | OIDC client secret (confidential client)                                                                                        |
| `OIDC_REDIRECT_URI`         | yes       | callback URL, e.g. `https://dashboard.example.com/auth/callback`                                                                |
| `COOKIE_NAME`               | no        | session cookie name                                                                                                             |
| `ACCESS_TOKEN_SKEW_SECONDS` | no (60)   | proactively refresh the access token this many seconds before expiry                                                            |

## Development

Configuration is read from environment variables. For local testing you can
create a `.env` file in the working directory (it is loaded automatically via
`dotenv`); real deployment sets the environment variables directly.

```sh
pnpm install
pnpm run dev            # tsx watch
pnpm run typecheck
pnpm run build          # compiles to dist/ and copies views
pnpm start
```
