import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { ExtIcon } from "./ext-icon";

const PNG = "data:image/png;base64,iVBORw0KGgo=";

describe("ExtIcon", () => {
  it("draws the extension's icon, a PNG data URL, at the size asked, as decoration", () => {
    const { container } = render(<ExtIcon src={PNG} size={40} />);
    const img = container.querySelector("img");
    expect(img).toHaveAttribute("src", PNG);
    expect(img).toHaveAttribute("alt", "");
    expect(img).toHaveAttribute("width", "40");
    expect(img).toHaveAttribute("height", "40");
  });

  it("gives the icon a thin edge in the light theme only, on its tile's corners", () => {
    for (const [size, corners] of [[16, "rounded-sm"], [32, "rounded-2xl"], [40, "rounded-2xl"], [48, "rounded-2xl"]] as const) {
      const { container, unmount } = render(<ExtIcon src={PNG} size={size} />);
      const classes = container.querySelector("img")?.classList;
      for (const name of ["ring-1", "ring-border", "dark:ring-0", corners]) expect(classes, `${size}: ${name}`).toContain(name);
      unmount();
    }
  });

  it("comes at 16 px too, a tab's size", () => {
    const drawn = render(<ExtIcon src={PNG} size={16} />);
    const img = drawn.container.querySelector("img");
    expect(img).toHaveAttribute("width", "16");
    expect(img?.classList).toContain("size-4");
    drawn.unmount();
    const { container } = render(<ExtIcon src={undefined} size={16} />);
    expect(container.querySelector("span")?.classList).toContain("size-4");
  });

  it("draws the kind's icon without one, or for anything but a PNG data URL", () => {
    for (const src of [undefined, "", "https://example.com/icon.png", "data:image/svg+xml;base64,PHN2Zy8+", "javascript:alert(1)"]) {
      const { container, unmount } = render(<ExtIcon src={src} size={32} />);
      expect(container.querySelector("img")).toBeNull();
      expect(container.querySelector("svg")).not.toBeNull();
      unmount();
    }
  });
});
