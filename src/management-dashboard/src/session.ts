// In-memory session store.
//
// Sessions hold the OIDC access + refresh tokens server-side; the browser
// only ever holds an opaque session id cookie. Tokens never reach the browser.
//
// Being in-memory means sessions are lost on restart/scale-out. That is
// acceptable for a rarely-used management dashboard: users simply re-authenticate.
import { randomBytes } from "node:crypto";

export interface Session {
  /** The id token subject (user identifier), mirrored from the OIDC id token. */
  subject: string;
  name: string;
  email: string;
  customerId: string;
  /** OIDC access token, sent to the gRPC management service. */
  accessToken: string;
  /** OIDC refresh token (obtained via the `offline_access` scope). */
  refreshToken: string;
  /** When the access token was issued/refreshed (ms since epoch). */
  accessTokenIssuedAt: number;
  /** Access token lifetime in seconds (from the token endpoint). */
  accessTokenExpiresIn: number;
  /** Expiry of the whole session (ms since epoch), derived from the refresh token. */
  expiresAt: number;
  createdAt: number;
  /** One-shot message shown on the next page render, then cleared. */
  flash?: { type: 'success' | 'error'; message: string };
}

export class SessionStore {
  private readonly sessions = new Map<string, Session>();

  /** Create a new session and return its opaque id. */
  create(session: Omit<Session, "createdAt">): {
    sessionId: string;
    session: Session;
  } {
    const sessionId = randomBytes(32).toString("base64url");
    const full: Session = { ...session, createdAt: Date.now() };
    this.sessions.set(sessionId, full);
    return { sessionId, session: full };
  }

  get(id: string): Session | undefined {
    const session = this.sessions.get(id);
    if (!session) {
      return undefined;
    }
    if (session.expiresAt <= Date.now()) {
      this.sessions.delete(id);
      return undefined;
    }
    return session;
  }

  delete(id: string): void {
    this.sessions.delete(id);
  }
}
