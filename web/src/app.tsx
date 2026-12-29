import { Suspense } from "react";

import { AskProvider } from "@/components/ask/ask-state";
import { AppShell } from "@/components/layout/app-shell";
import { ErrorBoundary } from "@/components/error-boundary";
import { Loading } from "@/components/states";
import { RouterProvider, Routes, useLocation } from "@/lib/router";
import { SessionGate, SessionProvider } from "@/lib/session";
import { ThemeProvider } from "@/lib/theme";
import { NotFound } from "@/views/not-found";

import { ROUTES } from "./routes";

function Page() {
  const { pathname } = useLocation();
  return (
    <ErrorBoundary resetKey={pathname}>
      {/* a page is a lazy chunk (routes.tsx): Loading until it is here; a failed chunk is the boundary's */}
      <Suspense fallback={<Loading />}>
        <Routes routes={ROUTES} fallback={<NotFound />} />
      </Suspense>
    </ErrorBoundary>
  );
}

export function App() {
  return (
    <ThemeProvider>
      <RouterProvider>
        <SessionProvider>
          <SessionGate>
            {/* this tab's ask thread, shown by the header's panel and the Ask page alike */}
            <AskProvider>
              <AppShell>
                <Page />
              </AppShell>
            </AskProvider>
          </SessionGate>
        </SessionProvider>
      </RouterProvider>
    </ThemeProvider>
  );
}
