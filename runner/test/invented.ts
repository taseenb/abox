import { createHash } from "node:crypto";

/**
 * An invented key: `prefix`, then `length` characters made from it, the same each time. A key written out in a test is
 * a find for every secret scanner; one made here is in no file, and the masker sees the same shape.
 */
export function invented(prefix: string, length = 24): string {
  let body = "";
  for (let n = 0; body.length < length; n += 1) body += createHash("sha256").update(`${prefix}${n}`).digest("base64").replace(/\W/g, "");
  return prefix + body.slice(0, length);
}

/** A PEM block of `kind` ("RSA PRIVATE KEY") around `body`. */
export const pemBlock = (kind: string, body: string): string => `-----BEGIN ${kind}-----\n${body}\n-----END ${kind}-----`;
