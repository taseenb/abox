import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { Button } from "./button";
import { Sheet } from "./sheet";

// The sheet is modal; Tab never reaches the page behind its backdrop
describe("Sheet", () => {
  it("wraps Tab from its last control to its first (the close button), and Shift+Tab back", async () => {
    const user = userEvent.setup();
    render(
      <>
        <button type="button">Behind</button>
        <Sheet title="Ask abox" onClose={() => undefined} footer={<Button>Send</Button>}>
          <p>The answer.</p>
        </Sheet>
      </>,
    );
    const close = screen.getByRole("button", { name: "Close" });
    const send = screen.getByRole("button", { name: "Send" });
    expect(screen.getByRole("dialog", { name: "Ask abox" })).toHaveFocus();
    await user.tab();
    expect(close).toHaveFocus();
    await user.tab();
    expect(send).toHaveFocus();
    await user.tab();
    expect(close).toHaveFocus();
    await user.tab({ shift: true });
    expect(send).toHaveFocus();
    expect(screen.getByRole("button", { name: "Behind" })).not.toHaveFocus();
  });
});
