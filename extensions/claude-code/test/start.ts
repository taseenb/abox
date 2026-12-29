// The service as src/server.ts starts it, over a test's SDK and binary: start.ts SOCKET SDK_MODULE BIN.
import { main } from "../src/server.ts";

const [socket = "", sdk = "", bin = ""] = process.argv.slice(2);
await main([socket], process.env, { sdk, bin });
