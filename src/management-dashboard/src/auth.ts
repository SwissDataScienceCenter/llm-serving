// OIDC Authorization Code + PKCE flow against authentik.
//
// The Node server performs the whole flow: it redirects the browser to
// authentik, handles the callback, exchanges the authorization code for tokens,
// stores them in the in-memory session store, and sets an opaque session cookie
// in the browser. The access token is used to call the gRPC management service;
// the refresh token (from the `offline_access` scope) is used to mint new access
// tokens silently. Neither token ever reaches the browser.
import { createHash, randomBytes } from "node:crypto";

import type { Config } from "./config";
import { SessionStore, type Session } from "./session";

/** Well-known OIDC metadata fetched from the issuer on startup. */
interface OidcDiscovery {
  issuer: string;
  authorization_endpoint: string;
  token_endpoint: string;
  jwks_uri: string;
  userinfo_endpoint?: string;
  scopes_supported?: string[];
  code_challenge_methods_supported?: string[];
}

interface TokenResponse {
  access_token: string;
  refresh_token?: string;
  id_token?: string;
  expires_in?: number;
  token_type?: string;
  scope?: string;
}

/**
 * Encapsulates OIDC discovery, the PKCE authorize redirect, the code exchange
 * and refresh. Thin wrapper around authentik's standard endpoints, using the
 * global `fetch`.
 */
export class Oidc {
  private readonly config: Config;
  private readonly store: SessionStore;
  private discovery?: OidcDiscovery;

  constructor(config: Config, store: SessionStore) {
    this.config = config;
    this.store = store;
  }

  /** Fetch and cache the issuer metadata. */
  async init(): Promise<OidcDiscovery> {
    const wellKnown = this.wellKnownUrl();
    const res = await fetch(wellKnown);
    if (!res.ok) {
      throw new Error(`OIDC discovery failed: ${res.status} ${res.statusText}`);
    }
    this.discovery = (await res.json()) as OidcDiscovery;
    return this.discovery;
  }

  /**
   * The OpenID configuration document URL.
   *
   * The issuer is not necessarily at the host root (e.g. authentik providers
   * live under `/application/o/<slug>/`). A leading `/` would resolve against
   * the host root and drop that path, so we build the well-known URL relative
   * to the issuer and ensure the issuer ends with a trailing slash.
   */
  private wellKnownUrl(): URL {
    const issuer = this.config.oidcIssuer.endsWith("/")
      ? this.config.oidcIssuer
      : `${this.config.oidcIssuer}/`;
    return new URL(".well-known/openid-configuration", issuer);
  }

  private async metadata(): Promise<OidcDiscovery> {
    return this.discovery ?? (await this.init());
  }

  /** Build the authorization URL for the given PKCE challenge and state. */
  async authorizationUrl(
    state: string,
    codeChallenge: string,
  ): Promise<string> {
    const meta = await this.metadata();
    const url = new URL(meta.authorization_endpoint);
    url.searchParams.set("response_type", "code");
    url.searchParams.set("client_id", this.config.oidcClientId);
    url.searchParams.set("redirect_uri", this.config.oidcRedirectUri);
    url.searchParams.set(
      "scope",
      "openid email profile offline_access customer_id",
    );
    url.searchParams.set("state", state);
    url.searchParams.set("code_challenge", codeChallenge);
    url.searchParams.set("code_challenge_method", "S256");
    return url.toString();
  }

  /**
   * Exchange the authorization code for tokens and create a session.
   * Returns the session id to set as the cookie.
   */
  async exchangeCode(
    code: string,
    verifier: string,
    expectedState: string,
    receivedState: string,
  ): Promise<{ sessionId: string; session: Session }> {
    if (receivedState !== expectedState) {
      throw new Error("OIDC state mismatch");
    }
    const meta = await this.metadata();

    const body = new URLSearchParams({
      grant_type: "authorization_code",
      code,
      redirect_uri: this.config.oidcRedirectUri,
      client_id: this.config.oidcClientId,
      code_verifier: verifier,
    });
    if (this.config.oidcClientSecret) {
      body.set("client_secret", this.config.oidcClientSecret);
    }

    const tokens = await this.requestToken(meta, body);
    const profile = await this.fetchProfile(meta, tokens.access_token);

    // Refresh token validity defaults to 30 days if not derivable from the id token.
    const expiresAt = Date.now() + (tokens.expires_in ?? 3600) * 1000;
    const session: Omit<Session, "createdAt"> = {
      subject: profile.sub,
      name: profile.name ?? "",
      email: profile.email ?? "",
      accessToken: tokens.access_token,
      refreshToken: tokens.refresh_token ?? "",
      accessTokenIssuedAt: Date.now(),
      accessTokenExpiresIn: tokens.expires_in ?? 3600,
      expiresAt,
    };
    return this.store.create(session);
  }

  /** Use the refresh token to obtain a new access token and update the session. */
  async refresh(session: Session): Promise<void> {
    if (!session.refreshToken) {
      throw new Error("session has no refresh token");
    }
    const meta = await this.metadata();
    const body = new URLSearchParams({
      grant_type: "refresh_token",
      refresh_token: session.refreshToken,
      client_id: this.config.oidcClientId,
      scope: "openid email profile offline_access customer_id",
    });
    if (this.config.oidcClientSecret) {
      body.set("client_secret", this.config.oidcClientSecret);
    }
    const tokens = await this.requestToken(meta, body);

    session.accessToken = tokens.access_token;
    if (tokens.refresh_token) {
      // Some providers rotate the refresh token; keep the newest.
      session.refreshToken = tokens.refresh_token;
    }
    session.accessTokenIssuedAt = Date.now();
    session.accessTokenExpiresIn = tokens.expires_in ?? 3600;
  }

  /** Whether the session's access token is near expiry and should be refreshed. */
  isAccessTokenExpiringSoon(session: Session, skewSeconds: number): boolean {
    const issuedAt = session.accessTokenIssuedAt;
    const expiresAt = issuedAt + session.accessTokenExpiresIn * 1000;
    return expiresAt - skewSeconds * 1000 <= Date.now();
  }

  private async requestToken(
    meta: OidcDiscovery,
    body: URLSearchParams,
  ): Promise<TokenResponse> {
    const res = await fetch(meta.token_endpoint, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body,
    });
    if (!res.ok) {
      const text = await res.text().catch(() => "");
      throw new Error(`token endpoint failed: ${res.status} ${text}`);
    }
    return (await res.json()) as TokenResponse;
  }

  private async fetchProfile(
    meta: OidcDiscovery,
    accessToken: string,
  ): Promise<Record<string, string>> {
    if (!meta.userinfo_endpoint) {
      return { sub: "unknown" };
    }
    const res = await fetch(meta.userinfo_endpoint, {
      headers: { Authorization: `Bearer ${accessToken}` },
    });
    if (!res.ok) {
      throw new Error(`userinfo endpoint failed: ${res.status}`);
    }
    return (await res.json()) as Record<string, string>;
  }
}

/** Generate a PKCE code verifier and its S256 challenge. */
export function generatePkce(): { verifier: string; challenge: string } {
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  return { verifier, challenge };
}

/** Generate a random `state` value for CSRF protection. */
export function generateState(): string {
  return randomBytes(16).toString("hex");
}
