import { cleanup, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Markdown, NEST_MAX, TABLE_COLUMNS_MAX } from "./markdown";

/** The web's Markdown: the terminal renderer's subset, as React elements; every character of the text stays text. */

const draw = (text: string) => render(<Markdown text={text} />).container;

describe("the Markdown renderer", () => {
  it("draws headings below the panel's own, paragraphs joined across lines, emphasis and inline code", () => {
    const box = draw(["# Add a repository", "", "Run `abox repos add`, then", "**sync** the *configuration* and _check_ it.", "", "### Then", "", "snake_case and __init__ stay text."].join("\n"));
    expect(screen.getByRole("heading", { level: 3, name: "Add a repository" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 5, name: "Then" })).toBeInTheDocument();
    const para = screen.getByText(/^Run/);
    expect(para.tagName).toBe("P");
    expect(para).toHaveTextContent("Run abox repos add, then sync the configuration and check it.");
    expect(within(para).getByText("abox repos add").tagName).toBe("CODE");
    expect(within(para).getByText("sync").tagName).toBe("STRONG");
    expect(within(para).getByText("configuration").tagName).toBe("EM");
    expect(within(para).getByText("check").tagName).toBe("EM");
    expect(box).toHaveTextContent("snake_case and __init__ stay text.");
  });

  it("draws bullet and numbered lists, a list inside an item, and a numbered list's start", () => {
    draw(["- one", "- two", "  - two a", "  - two b", "- three", "", "3. third", "4. fourth"].join("\n"));
    const [bullets, inner, numbered] = screen.getAllByRole("list");
    expect(bullets?.tagName).toBe("UL");
    expect(within(bullets as HTMLElement).getAllByRole("listitem").map((item) => item.firstChild?.textContent)).toEqual(["one", "two", "two a", "two b", "three"]);
    expect(inner?.parentElement?.firstChild).toHaveTextContent("two");
    expect(within(inner as HTMLElement).getAllByRole("listitem")).toHaveLength(2);
    expect(numbered?.tagName).toBe("OL");
    expect(numbered).toHaveAttribute("start", "3");
    expect(within(numbered as HTMLElement).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["third", "fourth"]);
  });

  it("keeps a fenced code block as written, inside a list item too, and an unclosed one to the end", () => {
    const box = draw(["```sh", "abox repos add acme/web", "  abox config sync", "```", "", "- run:", "", "  ```", "  abox doctor", "  ```", "", "```", "left open"].join("\n"));
    const blocks = box.querySelectorAll("pre");
    expect([...blocks].map((block) => block.textContent)).toEqual(["abox repos add acme/web\n  abox config sync", "abox doctor", "left open"]);
    expect(blocks[1]?.closest("li")).not.toBeNull();
  });

  it("links only to an http or https address, in a new tab without an opener; any other is its text and address", () => {
    const box = draw("See [the docs](https://docs.example.com/web \"title\"), [plain](http://127.0.0.1:49381/), [**bold** link](https://example.com/b) and [here](docs/web.md).");
    const links = screen.getAllByRole("link");
    expect(links.map((link) => [link.textContent, link.getAttribute("href")])).toEqual([
      ["the docs", "https://docs.example.com/web"],
      ["plain", "http://127.0.0.1:49381/"],
      ["bold link", "https://example.com/b"],
    ]);
    for (const link of links) {
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
    }
    expect(within(links[2] as HTMLElement).getByText("bold").tagName).toBe("STRONG");
    expect(box).toHaveTextContent("and here (docs/web.md).");
  });

  it("draws the host after a link's text, as the CLI draws its address, unless the text is the address or its host", () => {
    const box = draw(
      [
        "See [the docs](https://docs.example.com/web), [plain](http://127.0.0.1:49381/), [**bold** link](https://example.com/b),",
        "[https://example.com/b](https://example.com/b), [example.com](https://example.com/), <https://example.com/x> and [](https://example.com/y).",
      ].join("\n"),
    );
    expect(box).toHaveTextContent(
      "See the docs (docs.example.com), plain (127.0.0.1:49381), bold link (example.com), https://example.com/b, example.com, https://example.com/x and https://example.com/y.",
    );
    const links = screen.getAllByRole("link");
    // the host is beside the link, not in it: its name stays its text, its address its title
    expect(links.map((link) => [link.textContent, link.getAttribute("title")])).toEqual([
      ["the docs", "https://docs.example.com/web"],
      ["plain", "http://127.0.0.1:49381/"],
      ["bold link", "https://example.com/b"],
      ["https://example.com/b", "https://example.com/b"],
      ["example.com", "https://example.com/"],
      ["https://example.com/x", "https://example.com/x"],
      ["https://example.com/y", "https://example.com/y"],
    ]);
    expect(screen.getByText("(docs.example.com)")).toHaveClass("text-muted-foreground");
  });

  it("draws a link's real host when its text names another, or a look-alike, as the browser goes to it", () => {
    const box = draw("[https://abox.example/docs](https://abox.example.evil.test/docs) [abox docs](https://аbox.example/docs)");
    expect(box).toHaveTextContent("https://abox.example/docs (abox.example.evil.test)");
    const lookalike = /abox docs \((xn--[a-z0-9-]+\.example)\)/.exec(box.textContent ?? "");
    expect(lookalike?.[1]).toMatch(/^xn--/);
  });

  it("draws a look-alike's host even when the address is its own text: bare, in <…>, or as a link's text", () => {
    for (const written of ["see https://аbox.example/docs", "see <https://аbox.example/docs>", "see [https://аbox.example/docs](https://аbox.example/docs)"]) {
      const box = draw(written);
      expect(box.textContent, written).toMatch(/аbox\.example\/docs \(xn--[a-z0-9-]+\.example\)/);
    }
    // an address written as the browser reads it, in any case, gets none
    expect(draw("see https://Example.com/docs and <https://example.com/a%20b>").textContent).toBe("see https://Example.com/docs and https://example.com/a%20b");
  });

  it("makes every block that may scroll sideways a named region the keyboard reaches: code, a table, a pipe block", () => {
    draw(["```", "sudo abox ext add opencode --model deepseek/deepseek-flash --set models.default=x", "```", "", "| a | b |", "| - | - |", "| 1 | 2 |", "", "| a | b |", "| 1 | 2 |"].join("\n"));
    const code = screen.getByRole("region", { name: "Code" });
    expect(code.tagName).toBe("PRE");
    expect(code).toHaveAttribute("tabindex", "0");
    const tables = screen.getAllByRole("region", { name: "Table" });
    expect(tables).toHaveLength(2);
    expect(tables[0]?.querySelector("table")).not.toBeNull();
    expect(tables[1]?.tagName).toBe("PRE");
    for (const t of tables) expect(t).toHaveAttribute("tabindex", "0");
  });

  it("draws a quote and a rule", () => {
    const box = draw(["> a **quoted** line", "> and its next", "", "---"].join("\n"));
    expect(box.querySelector("blockquote")).toHaveTextContent("a quoted line and its next");
    expect(box.querySelector("hr")).not.toBeNull();
  });

  it("draws a table: its header, its rows, inline code and emphasis in its cells", () => {
    const box = draw(
      [
        "The models:",
        "",
        "| Role / slot | Model |",
        "|---|---|",
        "| triage | `anthropic/claude-sonnet-5-5` |",
        "| builder | `anthropic/claude-opus-5-5#high` |",
        "| default (any role without its own) | **`anthropic/claude-sonnet-5-5#medium`** |",
        "| abox (used by `abox ask`) | the default model |",
        "",
        "After it.",
      ].join("\n"),
    );
    const table = box.querySelector("table");
    expect(table).not.toBeNull();
    expect(box.querySelector("pre")).toBeNull();
    const headers = within(table as HTMLElement).getAllByRole("columnheader");
    expect(headers.map((th) => th.textContent)).toEqual(["Role / slot", "Model"]);
    const rows = within(table as HTMLElement).getAllByRole("row").slice(1);
    expect(rows.map((tr) => [...tr.querySelectorAll("td")].map((td) => td.textContent))).toEqual([
      ["triage", "anthropic/claude-sonnet-5-5"],
      ["builder", "anthropic/claude-opus-5-5#high"],
      ["default (any role without its own)", "anthropic/claude-sonnet-5-5#medium"],
      ["abox (used by abox ask)", "the default model"],
    ]);
    expect(rows[0]?.querySelector("td:last-child code")).toHaveTextContent("anthropic/claude-sonnet-5-5");
    expect(rows[2]?.querySelector("strong code")).not.toBeNull();
    expect(rows[3]?.querySelector("td code")).toHaveTextContent("abox ask");
    expect(box.querySelectorAll("p")).toHaveLength(2);
    // its figures line up in every column
    expect(table).toHaveClass("tabular-nums");
  });

  it("aligns a table's columns as its delimiter row says, fills short rows, cuts long ones and reads an escaped pipe", () => {
    const box = draw(["a | b | c", ":-- | :-: | --:", "1 | 2", "x | y | z | w", "`p\\|q` | r \\| s | t"].join("\n"));
    const cells = [...box.querySelectorAll("tr")].map((tr) => [...tr.children].map((cell) => cell.textContent));
    expect(cells).toEqual([
      ["a", "b", "c"],
      ["1", "2", ""],
      ["x", "y", "z"],
      ["p|q", "r | s", "t"],
    ]);
    const th = [...box.querySelectorAll("th")];
    expect(th.map((cell) => cell.className.match(/text-(left|center|right)\b/)?.[1] ?? "none")).toEqual(["left", "center", "right"]);
  });

  it("draws a pipe block that is no table as written: no delimiter row, other column counts, too many columns", () => {
    const wide = Array.from({ length: TABLE_COLUMNS_MAX + 1 }, (_, i) => `c${i}`);
    for (const lines of [
      ["| a | b |", "| c | d |"],
      ["| a | b |", "|---|---|---|", "| c | d |"],
      [`| ${wide.join(" | ")} |`, `|${wide.map(() => "---").join("|")}|`],
    ]) {
      const box = draw(lines.join("\n"));
      expect(box.querySelector("table")).toBeNull();
      expect(box.querySelector("pre")?.textContent).toBe(lines.join("\n"));
      cleanup();
    }
  });

  it("strikes ~~text~~ through, and leaves a lone ~ or an unclosed ~~ as text", () => {
    const box = draw("~~old~~ new, ~5 s, ~~ open");
    expect(box.querySelector("del")).toHaveTextContent(/^old$/);
    expect(box).toHaveTextContent("old new, ~5 s, ~~ open");
  });

  it("links an http(s) address written bare or in angle brackets, without the sentence's punctuation, and no other", () => {
    const box = draw(
      "See https://docs.example.com/a_(b), or <https://abox.example/x?y=1>. Not ftp://x.example, nothttps://y.example, <https://user:pw@z.example>, `https://code.example` or https://.",
    );
    const links = screen.getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual(["https://docs.example.com/a_(b)", "https://abox.example/x?y=1"]);
    expect(links.map((a) => a.textContent)).toEqual(["https://docs.example.com/a_(b)", "https://abox.example/x?y=1"]);
    // the address is its text: no host after it
    expect(box).toHaveTextContent("See https://docs.example.com/a_(b), or https://abox.example/x?y=1. Not ftp://x.example");
    expect(box).toHaveTextContent("<https://user:pw@z.example>");
    expect(box.querySelector("code")).toHaveTextContent("https://code.example");
  });

  it("draws a link whose text is a bare address with no host after it, and one link only", () => {
    const box = draw("[https://docs.example.com/x](https://docs.example.com/x)");
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(box.textContent).toBe("https://docs.example.com/x");
  });

  it("makes no element from HTML in the text, in code or in a link: it shows as text", () => {
    const text = [
      "<script>alert(1)</script>",
      "",
      'An image <img src=x onerror="alert(1)"> and <b>bold</b> and <a href="https://example.com">a</a>.',
      "",
      "[x](javascript:alert(1)) [y](JAVASCRIPT:alert(2)) [z](data:text/html,hi) [w](https://user:pw@example.com/) ![i](javascript:alert(3))",
      "",
      "`<iframe src=x>`",
      "",
      "```html",
      "<script>alert(4)</script>",
      "```",
      "",
      "- <style>body{display:none}</style>",
    ].join("\n");
    const box = draw(text);
    expect(box.querySelector("script, img, iframe, b, a, style")).toBeNull();
    expect(screen.queryByRole("link")).toBeNull();
    const handlers = [...box.querySelectorAll("*")].flatMap((element) => [...element.attributes].map((attribute) => attribute.name)).filter((name) => name.startsWith("on") || name === "href" || name === "src");
    expect(handlers).toEqual([]);
    for (const shown of [
      "<script>alert(1)</script>",
      '<img src=x onerror="alert(1)">',
      "<b>bold</b>",
      "x (javascript:alert(1))",
      "y (JAVASCRIPT:alert(2))",
      "z (data:text/html,hi)",
      "w (https://user:pw@example.com/)",
      "i (javascript:alert(3))",
      "<iframe src=x>",
      "<script>alert(4)</script>",
      "<style>body{display:none}</style>",
    ]) {
      expect(box.textContent).toContain(shown);
    }
  });
});

/**
 * An answer is the model's words, which a prompt injected through the question or a fact can steer: no text may blank
 * the page (a stack overflow in a render unmounts the app) or freeze the tab (a scan quadratic in the text's length).
 */
describe("the Markdown renderer against hostile text", () => {
  it(`nests quotes ${NEST_MAX} deep at most: a deeper one is its text`, () => {
    const box = draw(`${">".repeat(5000)} deep`);
    const quotes = box.querySelectorAll("blockquote");
    expect(quotes).toHaveLength(NEST_MAX);
    expect(quotes[NEST_MAX - 1]?.textContent).toBe(`${">".repeat(5000 - NEST_MAX)} deep`);
  });

  it(`nests lists ${NEST_MAX} deep at most, quotes counted: a deeper item is its item's text`, () => {
    const box = draw(Array.from({ length: 5000 }, (_, n) => `${" ".repeat(n)}- item ${n}`).join("\n"));
    expect(box.querySelectorAll("ul")).toHaveLength(NEST_MAX);
    const deepest = [...box.querySelectorAll("li")].at(-1)?.textContent ?? "";
    expect(deepest.startsWith(`item ${NEST_MAX - 1} - item ${NEST_MAX} - item ${NEST_MAX + 1} `)).toBe(true);
    expect(deepest.endsWith(" - item 4999")).toBe(true);
    cleanup();

    const quoted = draw(["- a", "  - b", "    - c"].map((line) => `${"> ".repeat(NEST_MAX - 2)}${line}`).join("\n"));
    expect(quoted.querySelectorAll("blockquote")).toHaveLength(NEST_MAX - 2);
    expect(quoted.querySelectorAll("ul")).toHaveLength(2);
    expect([...quoted.querySelectorAll("li")].map((item) => item.firstChild?.textContent)).toEqual(["a", "b - c"]);
  });

  it(`reads links in a link's text ${NEST_MAX} deep at most, and draws one anchor`, () => {
    const box = draw(`${"[".repeat(5000)}a${"](https://example.com/)".repeat(5000)}`);
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(box.textContent).toContain(`${"[".repeat(5000 - NEST_MAX)}a${"](https://example.com/)".repeat(5000 - NEST_MAX)}`);
  });

  it("draws 60 KB of unclosed emphasis, brackets and links, a long address or long blanks in time linear in the text", () => {
    const texts = [
      "*a ".repeat(20000),
      "_a ".repeat(20000),
      "**a ".repeat(15000),
      "[a ".repeat(20000),
      "[a](".repeat(15000),
      `[a](${">".repeat(60000)}a)`,
      `# a${" ".repeat(60000)}b`,
      `a|b\n|-${" ".repeat(60000)}x`,
      `-${" ".repeat(30000)}${"a".repeat(30000)}\u2028`,
      "~~a ".repeat(15000),
      "https://u:p@x".repeat(4600),
      `https://${"a".repeat(60000)}`,
      "<https://a ".repeat(6000),
      "h".repeat(60000),
      `| a | b |\n|---|---|\n${"| xx | yy |\n".repeat(500)}`,
      `| a |\n|---|\n| ${"x".repeat(30000)}${"|".repeat(30000)}`,
    ];
    for (const text of texts) {
      const start = performance.now();
      const box = draw(text);
      const took = performance.now() - start;
      expect(took, `${text.slice(0, 6)}…: ${Math.round(took)} ms`).toBeLessThan(250);
      expect(box.textContent?.length).toBeGreaterThan(1000);
      cleanup();
    }
    // the same scans, unchanged: an emphasis closed far away, a link after many unclosed brackets
    const far = draw(`*${"a ".repeat(5000)}b* and ${"[ ".repeat(3000)}[x](https://example.com/)`);
    expect(far.querySelector("em")?.textContent).toBe(`${"a ".repeat(5000)}b`);
    expect(screen.getByRole("link")).toHaveTextContent("x");
  });
});

describe("the Markdown renderer and bidirectional controls", () => {
  it("draws them as ?, code included, as the CLI does", () => {
    const { container } = render(<Markdown text={"run a \u202egnp.exe\u202c b\n\n```\nrm \u2066x\u2069 \u200fy\n```\n"} />);
    const text = container.textContent ?? "";
    expect(text).not.toMatch(/[\u061c\u200e\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069]/);
    expect(text).toContain("run a ?gnp.exe? b");
    expect(text).toContain("rm ?x? ?y");
    cleanup();
  });
});

describe("the Markdown renderer's emphasis", () => {
  it("never opens a span whose only closer comes before it", () => {
    const { container } = render(<Markdown text="x* and *y" />);
    expect(container.querySelector("em, strong")).toBeNull();
    expect(container.textContent).toBe("x* and *y");
    cleanup();
  });
});
