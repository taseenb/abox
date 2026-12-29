import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";

import { RouterProvider, Routes } from "@/lib/router";

/** Does not retry: a failing answer shows at once. */
/** Renders `ui` at `url`; `state` is the history entry's, as a navigateTo of the page's own code sets it. */
export function renderView(ui: ReactNode, url = "/", state?: string) {
  window.history.replaceState(state ?? null, "", url);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider>{ui}</RouterProvider>
    </QueryClientProvider>,
  );
}

export const askedFor = (urls: URL[], path: string): URL[] => urls.filter((url) => url.pathname === path);

export function renderRoute(pattern: string, element: ReactNode, url: string) {
  return renderView(<Routes routes={[{ path: pattern, element }]} fallback={<p>no route</p>} />, url);
}
