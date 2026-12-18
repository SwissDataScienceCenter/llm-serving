// Configuration for the management dashboard, read from the environment.
//
// A `.env` file in the working directory is loaded (if present) so local testing
// is easy; real deployment sets environment variables directly.
//
// The dashboard runs as its own pod in the same cluster/namespace as the
// extension service, so it can reach the gRPC management service via the
// in-cluster Kubernetes Service.
import "dotenv/config";

export interface Config {
  /** TCP port the HTTP server listens on. */
  port: number;

  /** Address of the extension service's gRPC management endpoint. */
  grpcAddress: string;

  /**
   * URL of the authentik OIDC issuer, e.g. `https://authentik.example.com`.
   * Used for discovery (authorization, token, jwks endpoints).
   */
  oidcIssuer: string;

  /** OIDC client id (public client, PKCE). */
  oidcClientId: string;

  /** OIDC client secret. May be empty for a public client. */
  oidcClientSecret: string;

  /** Absolute redirect URI registered in authentik, e.g. `https://dashboard.example.com/auth/callback`. */
  oidcRedirectUri: string;

  /** Cookie name for the opaque session id. */
  cookieName: string;

  /** Lifetime of an access token before we proactively refresh (seconds). */
  accessTokenSkewSeconds: number;

  /** Default key expiration, in days, used to pre-fill the create-key form. */
  defaultExpirationDays: number;
}

function required(name: string): string {
  const value = process.env[name];
  if (value === undefined || value === "") {
    throw new Error(`missing required environment variable: ${name}`);
  }
  return value;
}

function optional(name: string, fallback: string): string {
  return process.env[name] ?? fallback;
}

/**
 * Normalize the issuer to a full URL. The value may omit the scheme (e.g.
 * `authentik.example.com`); we default to `https://`. A trailing slash is kept
 * so the well-known document resolves relative to any provider path.
 */
function normalizeIssuer(issuer: string): string {
  const withScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(issuer)
    ? issuer
    : `https://${issuer}`;
  return withScheme.endsWith("/") ? withScheme : `${withScheme}/`;
}

export function loadConfig(): Config {
  return {
    port: Number(optional("PORT", "8080")),
    grpcAddress: required("GRPC_ADDRESS"),
    oidcIssuer: normalizeIssuer(required("OIDC_ISSUER")),
    oidcClientId: required("OIDC_CLIENT_ID"),
    oidcClientSecret: optional("OIDC_CLIENT_SECRET", ""),
    oidcRedirectUri: required("OIDC_REDIRECT_URI"),
    cookieName: optional("COOKIE_NAME", "dashboard_session"),
    accessTokenSkewSeconds: Number(optional("ACCESS_TOKEN_SKEW_SECONDS", "60")),
    defaultExpirationDays: Number(optional("DEFAULT_EXPIRATION_DAYS", "365")),
  };
}
