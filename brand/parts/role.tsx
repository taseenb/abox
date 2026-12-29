import { join } from "./badge";
import type { Role as Agent } from "../atlas/data.ts";

/** The four roles of `brand/roles.json`: the explorer has no colour, so it has no square. */
type RoleId = Exclude<Agent, "explorer">;

/**
 * A role (`brand/roles.json`), in HTML: the role's square (its neon, in a hairline of `--agent-ROLE`), then its name in lower case.
 * The colour is a class (`brand/css/parts.css`), and the name is text, so the colour is never the only sign.
 */
export function Role({ role, name, className }: { role: RoleId; name: string; className?: string }) {
  return (
    <span className={join("abox-role", `abox-role-${role}`, className)}>
      <span className="abox-role-square" aria-hidden="true" />
      <span className="abox-role-name">{name}</span>
    </span>
  );
}
