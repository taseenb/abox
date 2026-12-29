import { Component, type ErrorInfo, type ReactNode } from "react";

import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

/** Most often a tab opened before `abox upgrade` replaced the build. The regex holds the browsers' own words. */
export const chunkFailed = (error: Error): boolean => /dynamically imported module|Importing a module script failed/i.test(error.message);

interface Props {
  children: ReactNode;
  resetKey?: string;
  /** What shows in place of the children that failed; a page's alert and Reload button when none is given. */
  fallback?: (error: Error) => ReactNode;
}

export class ErrorBoundary extends Component<Props, { error: Error | null; key: string | undefined }> {
  override state = { error: null as Error | null, key: this.props.resetKey };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  static getDerivedStateFromProps(props: { resetKey?: string }, state: { error: Error | null; key: string | undefined }) {
    return props.resetKey !== state.key ? { error: null, key: props.resetKey } : null;
  }

  override componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("page failed to render", error, info.componentStack);
  }

  override render() {
    if (this.state.error === null) return this.props.children;
    if (this.props.fallback !== undefined) return this.props.fallback(this.state.error);
    return (
      <div className="space-y-4">
        {chunkFailed(this.state.error) ? (
          <Alert variant="warning" title="This page could not be loaded">
            The browser could not fetch the page's code ({this.state.error.message}). The box's web UI may have changed since this tab opened. Reload the page to get the new version.
          </Alert>
        ) : (
          <Alert variant="danger" title="This page could not be shown">
            Something in the data was not what the page expected ({this.state.error.message}). This page only reads, so the box and its data are not changed.
          </Alert>
        )}
        <Button variant="outline" onClick={() => window.location.reload()}>
          Reload
        </Button>
      </div>
    );
  }
}
