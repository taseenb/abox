// icons.mjs: writes brand/atlas/icons/*.svg from icons.ts. `node brand/atlas/gallery/icons.mjs`
import { mkdirSync, writeFileSync } from "node:fs";
import { ICONS, iconFile } from "../icons.ts";

const dir = new URL("../icons/", import.meta.url);
mkdirSync(dir, { recursive: true });
for (const [name, icon] of Object.entries(ICONS)) writeFileSync(new URL(`${name}.svg`, dir), iconFile(icon));
