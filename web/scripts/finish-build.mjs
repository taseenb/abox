import { writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { licenseText } from "./licenses.mjs";

/** After `vite build`: the licences of what `dist/` holds. */
const root = join(dirname(fileURLToPath(import.meta.url)), "..");
writeFileSync(join(root, "dist", "THIRD_PARTY_LICENSES.txt"), licenseText(root));
process.stdout.write("dist/THIRD_PARTY_LICENSES.txt written\n");
