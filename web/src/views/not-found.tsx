import { Signpost } from "lucide-react";

import { buttonVariants } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/controls";
import { Page } from "@/components/ui/layout";
import { KIND_ICONS } from "@/lib/icons";
import { Link } from "@/lib/router";
import { useTitle } from "@/lib/title";

export function NotFound() {
  useTitle("Page not found");
  return (
    <Page icon={KIND_ICONS.page} title="Page not found" description="There is no page at this address.">
      <EmptyState
        icon={Signpost}
        title="Nothing lives here"
        action={
          <Link to="/" className={buttonVariants({ variant: "outline" })}>
            Go to the overview
          </Link>
        }
      >
        The link may be mistyped, or it may point at a page this box does not have.
      </EmptyState>
    </Page>
  );
}
