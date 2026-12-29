/**
 * The browser sends the session's cookie to every port of this host, so the cookie alone is no session. The login also
 * gives this page a secret, kept where only this port's pages read it. It is never sent: each request carries a proof
 * made with it, for that request alone, so another program that answers on this port learns nothing that it can use for
 * a request of its own. The server checks the same words (`proofOf`, runner/src/web/auth.ts).
 */

const KEY = "abox-web-secret";
/** For a browser that refuses the storage: the login then lasts until the page is loaded again. */
let kept: string | null = null;

/** Read at each request: another tab may have logged in again. */
function secret(): string | null {
  try {
    return window.localStorage.getItem(KEY) ?? kept;
  } catch {
    return kept;
  }
}

export function keepSecret(value: string): void {
  kept = value;
  try {
    window.localStorage.setItem(KEY, value);
  } catch {
    // kept in memory
  }
}

export function forgetSecret(): void {
  kept = null;
  try {
    window.localStorage.removeItem(KEY);
  } catch {
    // nothing was stored
  }
}

function base64url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
}

export interface Asked {
  method: string;
  host: string;
  /** The path with its query, as the browser writes it in the request. */
  target: string;
  page: string;
  via: string;
  body: string;
}

export async function proofOf(key: string, nonce: string, asked: Asked): Promise<string> {
  const text = [asked.method, asked.host, asked.target, nonce, asked.page, asked.via, asked.body].join("\n");
  const encoder = new TextEncoder();
  const hmac = await crypto.subtle.importKey("raw", encoder.encode(key), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return `${nonce}.${base64url(new Uint8Array(await crypto.subtle.sign("HMAC", hmac, encoder.encode(text))))}`;
}

type Init = Omit<RequestInit, "headers" | "body" | "method"> & { method: string; headers: Record<string, string>; body?: string };

/** `fetch` of this box's API, with the login's cookie and the request's proof. */
export async function provenFetch(path: string, init: Init): Promise<Response> {
  for (;;) {
    const key = secret();
    const headers = { ...init.headers };
    if (key !== null) {
      const url = new URL(path, window.location.href);
      headers["X-Abox-Proof"] = await proofOf(key, base64url(crypto.getRandomValues(new Uint8Array(16))), {
        method: init.method,
        host: url.host,
        target: url.pathname + url.search,
        page: headers["X-Abox-Page"] ?? "",
        via: headers["X-Abox-Via"] ?? "",
        body: init.body ?? "",
      });
    }
    const response = await fetch(path, { ...init, headers, credentials: "same-origin", cache: "no-store" });
    if (response.status !== 401 || key === null) return response;
    // refused, so not acted on: another tab's new login replaced this secret, or the session has ended
    if (secret() === key) {
      forgetSecret();
      return response;
    }
  }
}
