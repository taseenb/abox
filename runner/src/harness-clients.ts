/**
 * agent-harness@1's clients by harness id: the default's is agentd's own; another installed harness's is made
 * at its first use, its socket (`agent-harness-1/ID.sock`) found again at each request (its unit may come and go).
 */
import type { HarnessClient } from "./contracts.js";
import { httpHarness } from "./contracts-http.js";
import { harnessSocket, providersDir } from "./providers.js";

export function harnessClients(defaultId: string, defaultClient: HarnessClient): (id: string) => HarnessClient {
  const clients = new Map<string, HarnessClient>([[defaultId, defaultClient]]);
  return (id) => {
    let client = clients.get(id);
    if (!client) {
      client = httpHarness({ socket: () => harnessSocket(providersDir(), id) });
      clients.set(id, client);
    }
    return client;
  };
}
