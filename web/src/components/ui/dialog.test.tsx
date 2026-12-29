import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { Button } from "./button";
import { Dialog } from "./dialog";
import { Sheet } from "./sheet";

function Page({ open = true }: { open?: boolean }) {
  return (
    <>
      <button type="button">Behind</button>
      {open ? (
        <Dialog
          title="Apply this change?"
          onClose={() => undefined}
          actions={
            <>
              <Button variant="outline">Cancel</Button>
              <Button>Apply</Button>
            </>
          }
        >
          <p>The plan.</p>
        </Dialog>
      ) : null}
    </>
  );
}

// A modal holds the keyboard; Tab never reaches the page behind its backdrop
describe("Dialog", () => {
  it("wraps Tab from its last control to its first, and Shift+Tab from its first to its last", async () => {
    const user = userEvent.setup();
    render(<Page />);
    const cancel = screen.getByRole("button", { name: "Cancel" });
    const apply = screen.getByRole("button", { name: "Apply" });
    await user.tab();
    expect(cancel).toHaveFocus();
    await user.tab();
    expect(apply).toHaveFocus();
    await user.tab();
    expect(cancel).toHaveFocus();
    await user.tab({ shift: true });
    expect(apply).toHaveFocus();
  });

  it("keeps Shift+Tab from the panel itself, where focus goes on open, inside the panel", async () => {
    const user = userEvent.setup();
    render(<Page />);
    expect(screen.getByRole("dialog", { name: "Apply this change?" })).toHaveFocus();
    await user.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Apply" })).toHaveFocus();
    expect(screen.getByRole("button", { name: "Behind" })).not.toHaveFocus();
  });

  it("leaves Tab alone on the page when it is closed", async () => {
    const user = userEvent.setup();
    render(<Page open={false} />);
    await user.tab();
    expect(screen.getByRole("button", { name: "Behind" })).toHaveFocus();
  });

  it("lets only the topmost of two open modals hold Tab", async () => {
    const user = userEvent.setup();
    render(
      <>
        <Dialog title="Below" actions={<Button>Below's</Button>}>
          <p>Under.</p>
        </Dialog>
        <Dialog title="Above" actions={<Button>Above's</Button>}>
          <p>Over.</p>
        </Dialog>
      </>,
    );
    await user.tab();
    expect(screen.getByRole("button", { name: "Above's" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Above's" })).toHaveFocus();
  });

  // an answer's Review opens over the ask panel; its Escape closes the Review, not the panel under it
  it("closes only the topmost of two open modals on Escape", async () => {
    const user = userEvent.setup();
    const closed: string[] = [];
    function Two() {
      const [above, setAbove] = useState(true);
      return (
        <>
          <Sheet title="Below" onClose={() => closed.push("below")}>
            <p>Under.</p>
          </Sheet>
          {above ? (
            <Dialog title="Above" onClose={() => (closed.push("above"), setAbove(false))} actions={<Button>Above's</Button>}>
              <p>Over.</p>
            </Dialog>
          ) : null}
        </>
      );
    }
    render(<Two />);
    await user.keyboard("{Escape}");
    expect(closed).toEqual(["above"]);
    expect(screen.queryByRole("dialog", { name: "Above" })).toBeNull();
    await user.keyboard("{Escape}");
    expect(closed).toEqual(["above", "below"]);
  });
});
