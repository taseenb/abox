import { config } from "../config";
import { direct, quickstart } from "../copy-sections";
import { Code } from "../parts/blocks";
import { Points, RichText, Section } from "../parts/text";

/**
 * Quickstart: what you need, then, the column's whole width (the install line stays whole), the
 * commands in one block with a copy button (the client's install line when `quickstart.clientInstall` is on), then a start in each mode, side by side.
 */
export function Quickstart() {
  const { start } = quickstart;
  const [open] = direct.steps;
  const steps = [...(config.quickstart.clientInstall ? [quickstart.client] : []), ...quickstart.code];
  const lines = steps.flatMap((step, i) => [...(i > 0 ? [""] : []), ...step]);
  return (
    <Section id="quickstart" label={quickstart.label} title={quickstart.title}
      after={
        <div className="space-y-6">
          <Code lines={lines} />
          <h3 className="pt-8 text-[22px]">{start.title}</h3>
          <div className="grid gap-6 md:grid-cols-2 md:gap-12">
            <div className="min-w-0 space-y-3">
              <h4 className="text-[18px]">{start.autonomous.title}</h4>
              <p className="text-muted"><RichText text={start.autonomous.text} /></p>
              <Code lines={start.autonomous.code} />
            </div>
            <div className="min-w-0 space-y-3">
              <h4 className="text-[18px]">{start.direct.title}</h4>
              <p className="text-muted"><RichText text={start.direct.text} /></p>
              {open && "byHarness" in open ? <Code name="quickstart" byHarness={open.byHarness} /> : null}
            </div>
          </div>
        </div>
      }>
      <p className="mb-3">{quickstart.needs}</p>
      <Points points={quickstart.need} />
    </Section>
  );
}
