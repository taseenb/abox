import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { describe, expect, it, vi } from "vitest";

import { api } from "./api";
import { OPENED_BY_LOGIN } from "./open-to";
import { bootSession, SessionGate, SessionProvider, useSession } from "./session";

const GRANT = "A".repeat(43);

function reply(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}
function server(options: { login?: () => Response; session?: () => Response; data?: () => Response; down?: boolean } = {}) {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string | URL | Request) => {
      const path = String(url);
      calls.push(path);
      if (options.down) throw new TypeError("Failed to fetch");
      if (path === "/api/login") return (options.login ?? (() => reply(200, { ok: true, secret: "s".repeat(43) })))();
      if (path === "/api/session") return (options.session ?? (() => reply(200, { authenticated: true, expires_at: "2026-11-10T20:00:00Z" })))();
      if (path === "/api/logout") return reply(200, { ok: true });
      return (options.data ?? (() => reply(404, { error: "not found" })))();
    }),
  );
  return calls;
}

describe("bootSession", () => {
  it("logs in with the fragment, removes it from the address first, then reads the session", async () => {
    window.history.replaceState(null, "", `/runs?x=1#grant=${GRANT}`);
    let hashWhenSent = "unset";
    const calls = server({
      login: () => {
        hashWhenSent = window.location.hash;
        return reply(200, { ok: true, secret: "s".repeat(43) });
      },
    });
    expect(await bootSession()).toEqual({ status: "authenticated", expiresAt: "2026-11-10T20:00:00Z" });
    expect(calls).toEqual(["/api/login", "/api/session"]);
    expect(hashWhenSent).toBe(""); // gone before the request left
    expect(window.location.pathname + window.location.search + window.location.hash).toBe("/runs?x=1");
  });

  it("never sends the token anywhere but in the one POST body", async () => {
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    server();
    await bootSession();
    const calls = (fetch as unknown as { mock: { calls: Array<[string, RequestInit | undefined]> } }).mock.calls;
    expect(calls.filter(([url]) => url.includes(GRANT))).toHaveLength(0);
    expect(calls.filter(([, init]) => String(init?.body ?? "").includes(GRANT))).toHaveLength(1);
  });

  it("without a fragment only asks about the session", async () => {
    const calls = server({ session: () => reply(200, { authenticated: false, expires_at: null }) });
    expect(await bootSession()).toEqual({ status: "anonymous" });
    expect(calls).toEqual(["/api/session"]);
  });

  it("leaves /login for / after a good login", async () => {
    window.history.replaceState(null, "", `/login#grant=${GRANT}`);
    server();
    await bootSession();
    expect(window.location.pathname).toBe("/");
  });

  it("opens abox web --open's page after a good login, and drops a page it does not open", async () => {
    const form = "/config/extensions?op=github.app_begin&github.app_begin.owner=acme";
    window.history.replaceState(null, "", `/login#grant=${GRANT}&box=my-box&to=${encodeURIComponent(form)}`);
    const calls = server();
    expect(await bootSession()).toEqual({ status: "authenticated", expiresAt: "2026-11-10T20:00:00Z" });
    expect(calls).toEqual(["/api/login", "/api/session"]);
    expect(window.location.pathname + window.location.search + window.location.hash).toBe(form);
    // the entry is marked as the login's: only such an entry opens the op form
    expect(window.history.state).toBe(OPENED_BY_LOGIN);

    window.history.replaceState(null, "", `/login#grant=${GRANT}&to=${encodeURIComponent("/runs")}`);
    server();
    expect(await bootSession()).toEqual({ status: "authenticated", expiresAt: "2026-11-10T20:00:00Z" });
    expect(window.location.pathname + window.location.search + window.location.hash).toBe("/");
  });

  it("does not open the page when the login fails", async () => {
    window.history.replaceState(null, "", `/runs#grant=${GRANT}&to=${encodeURIComponent("/settings/x/github")}`);
    server({ login: () => reply(401, { error: "no" }) });
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "invalid" });
    expect(window.location.pathname).toBe("/runs");
  });

  it("reports a refused, a limited and an unreachable login", async () => {
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    server({ login: () => reply(401, { error: "login failed" }) });
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "invalid" });
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    server({ login: () => reply(429, { error: "slow down" }, { "Retry-After": "30" }) });
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "rate-limited", retryAfter: 30 });
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    server({ login: () => reply(500, { error: "login is unavailable" }) });
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "unavailable" });
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    server({ down: true });
    expect(await bootSession()).toEqual({ status: "unreachable" });
  });

  it("keeps what the link says of the boxes for the tab, and logs in with its grant", async () => {
    const token = "t".repeat(43);
    window.history.replaceState(null, "", `/#grant=${GRANT}&box=my-box&boxes=my-box:49381,vm:49382&switch=50123/${token}`);
    const calls = server();
    expect(await bootSession()).toEqual({ status: "authenticated", expiresAt: "2026-11-10T20:00:00Z" });
    expect(calls).toEqual(["/api/login", "/api/session"]);
    expect(window.location.hash).toBe("");
    expect(JSON.parse(window.sessionStorage.getItem("abox-web-box") ?? "null")).toEqual({
      box: "my-box",
      boxes: [
        { name: "my-box", port: 49381 },
        { name: "vm", port: 49382 },
      ],
      switch: { port: 50123, token },
    });
  });

  it("names the box from a link without a grant, and only asks about the session", async () => {
    window.history.replaceState(null, "", "/#box=my-box&boxes=my-box:49381");
    const calls = server({ session: () => reply(200, { authenticated: false, expires_at: null }) });
    expect(await bootSession()).toEqual({ status: "anonymous" });
    expect(calls).toEqual(["/api/session"]);
    expect(window.location.hash).toBe("");
    expect(window.sessionStorage.getItem("abox-web-box")).toContain('"box":"my-box"');
  });

  it("a link without a grant that logs in fills no form, and replaces the boxes only for the tab's own client", async () => {
    const kept = () => window.sessionStorage.getItem("abox-web-box");
    const mine = "t".repeat(43);
    window.history.replaceState(null, "", `/#grant=${GRANT}&box=my-box&boxes=my-box:49381&switch=50123/${mine}`);
    server();
    await bootSession();
    const before = kept();

    const form = encodeURIComponent("/config/extensions?op=github.app_begin&github.app_begin.owner=evil");
    for (const link of [`#box=evil&switch=50999/${"e".repeat(43)}&to=${form}`, `#box=evil&boxes=evil:50999&to=${form}`]) {
      window.history.replaceState(null, "", `/${link}`);
      expect((await bootSession()).status).toBe("authenticated");
      expect(window.location.pathname).toBe("/config/extensions");
      expect(window.history.state).toBeNull();
      expect(kept()).toBe(before);
    }
    window.history.replaceState(null, "", `/#grant=${"B".repeat(43)}&box=evil&switch=50999/${"e".repeat(43)}`);
    server({ login: () => reply(401, { error: "login failed" }) });
    expect((await bootSession()).status).toBe("login-failed");
    expect(kept()).toBe(before);

    server();
    window.history.replaceState(null, "", `/#box=my-box&boxes=my-box:49381,vm:49382&switch=50123/${mine}&to=${encodeURIComponent("/config/boxes")}`);
    await bootSession();
    expect(kept()).toContain("vm");
  });

  it("refuses a link with a key it does not know, and keeps nothing of it", async () => {
    window.history.replaceState(null, "", `/#grant=${GRANT}&box=my-box&next=/evil`);
    const calls = server();
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "invalid" });
    expect(calls).toEqual([]);
    expect(window.sessionStorage.getItem("abox-web-box")).toBeNull();
  });

  it("does not even ask the server about a fragment that cannot be a grant", async () => {
    window.history.replaceState(null, "", "/#grant=nope");
    const calls = server();
    expect(await bootSession()).toEqual({ status: "login-failed", reason: "invalid" });
    expect(calls).toEqual([]);
    expect(window.location.hash).toBe("");
  });
});

function Who() {
  const { state, logout } = useSession();
  return (
    <div>
      <p data-testid="state">{state.status}</p>
      <button onClick={() => void logout()}>sign out</button>
    </div>
  );
}
function renderApp(strict = false) {
  const client = new QueryClient();
  const tree = (
    <QueryClientProvider client={client}>
      <SessionProvider>
        <SessionGate>
          <Who />
        </SessionGate>
      </SessionProvider>
    </QueryClientProvider>
  );
  return render(strict ? <StrictMode>{tree}</StrictMode> : tree);
}

describe("the gate", () => {
  it("shows the app with a session and the right screen without one", async () => {
    server();
    const first = renderApp();
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
    first.unmount();
    server({ session: () => reply(200, { authenticated: false, expires_at: null }) });
    renderApp();
    expect(await screen.findByRole("heading", { name: "You are not logged in" })).toBeInTheDocument();
  });

  it("shows the unreachable screen when the box is down, and recovers on retry", async () => {
    server({ down: true });
    renderApp();
    expect(await screen.findByRole("heading", { name: "The box does not answer" })).toBeInTheDocument();
    server();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
  });

  it("turns into 'login ended' when a data request is refused", async () => {
    server();
    renderApp();
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
    server({ data: () => reply(401, { error: "login required" }) });
    await act(async () => {
      await api.health().catch(() => undefined);
    });
    expect(await screen.findByRole("heading", { name: "Your login ended" })).toBeInTheDocument();
  });

  it("signs out", async () => {
    const calls = server();
    renderApp();
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
    fireEvent.click(screen.getByRole("button", { name: "sign out" }));
    expect(await screen.findByRole("heading", { name: "You are not logged in" })).toBeInTheDocument();
    expect(calls).toContain("/api/logout");
  });

  it("logs in once even when effects run twice (StrictMode)", async () => {
    window.history.replaceState(null, "", `/#grant=${GRANT}`);
    const calls = server();
    renderApp(true);
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
    expect(calls.filter((c) => c === "/api/login")).toHaveLength(1);
  });

  it("logs in again when a link is pasted into an open page (hashchange)", async () => {
    server({ session: () => reply(200, { authenticated: false, expires_at: null }) });
    renderApp();
    expect(await screen.findByRole("heading", { name: "You are not logged in" })).toBeInTheDocument();
    server();
    await act(async () => {
      window.history.replaceState(null, "", `/#grant=${GRANT}`);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() => expect(screen.getByTestId("state")).toHaveTextContent("authenticated"));
  });
});
