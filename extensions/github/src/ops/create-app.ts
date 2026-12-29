/**
 * The github extension's App creation from the browser (ops app_begin and app_convert, listed in ops.ts): a hand-off to
 * GitHub's manifest form, then its callback with the code for the new App's key.
 *
 * The two ops are function declarations: ops.ts lists them and this file reads ops.ts's helpers, and a declared
 * function is there before either module runs.
 */
import type { OpRequest } from "abox:ext";

import { messageOf } from "../../lib/text.ts";
import { GitHubApp, SLUG_SHAPE } from "../auth/app.ts";
import { AppError, hostAway } from "../http/errors.ts";
import { rest } from "../http/rest.ts";
import { OPTIONAL_PERMISSIONS, REQUIRED_PERMISSIONS, parseAppCredential } from "../auth/app-seal.ts";
import { HINTS } from "../auth/hints.ts";
import { APP_KEY, GITHUB_WEB, REQUEST_TIMEOUT_MS, appSaid, keyRejected, modeOf, refused, str, type Answer, type OpContext } from "./ops.ts";

const PROJECT_URL = "https://github.com/taseenb/abox";
const APP_NAME_MAX = 34;
const CODE_SHAPE = /^[A-Za-z0-9_-]{1,200}$/;

/** The App manifest GitHub's form takes: abox's permissions (workflows when asked), no webhook, private. */
function appManifest(name: string, redirectUrl: string, workflows: boolean): string {
  const permissions: Record<string, string> = { ...REQUIRED_PERMISSIONS };
  if (workflows) Object.assign(permissions, OPTIONAL_PERMISSIONS);
  return JSON.stringify({
    name,
    url: PROJECT_URL,
    hook_attributes: { url: "https://example.invalid/abox-has-no-webhook", active: false },
    redirect_url: redirectUrl,
    public: false,
    default_permissions: permissions,
    default_events: [],
  });
}

/**
 * Why a new App's key may not replace the sealed one: GitHub accepts it (`accepted`), or its state is unknown (one call).
 * Null when it may: no key, the token's mode, a key that does not read, or one that GitHub rejects (a deleted App's box
 * can make a new one).
 */
async function keyKept(request: OpRequest, context: OpContext): Promise<{ accepted: boolean; why: string } | null> {
  const key = context.credential(APP_KEY);
  if (modeOf(request) !== "app" || key === null) return null;
  let app: GitHubApp;
  try {
    app = new GitHubApp({ credential: parseAppCredential(key), api: context.api });
  } catch {
    return null;
  }
  try {
    await app.app();
    return { accepted: true, why: "the box already acts as a GitHub App whose key GitHub accepts" };
  } catch (error) {
    if (keyRejected(error).rejected === true) return null;
    const away = error instanceof AppError ? hostAway(error) : null;
    const cause = (away?.hint ?? away?.message ?? appSaid(error)).replace(/\.$/, "");
    return { accepted: false, why: `the box already acts as a GitHub App, and abox could not test its key: ${cause}` };
  }
}

/** github.app_begin: GitHub's App manifest form (the user's account, or an organisation's), its owner kept. */
export async function appBegin(request: OpRequest, context: OpContext): Promise<Answer> {
  const kept = await keyKept(request, context);
  if (kept !== null) {
    return refused(kept.accepted ? `${kept.why}. A new App's key would replace it before the new App is installed. ${HINTS.appKeyWorks}` : `${kept.why}.`);
  }
  const callback = str(request.box.callback_url);
  if (callback === "") return refused("the App is created from the web page (the callback is the web's)");
  const org = str(request.args.org);
  const owner = org !== "" ? org : str(request.args.owner);
  if (owner === "") return refused("name the App's owner (owner or org): a private App installs only on its owner");
  const name = str(request.args.name) || `abox-${context.host || "box"}`.slice(0, APP_NAME_MAX);
  const action = org !== "" ? `${GITHUB_WEB}/organizations/${org}/settings/apps/new` : `${GITHUB_WEB}/settings/apps/new`;
  return {
    result: { name, owner, org: org !== "" },
    handoff: { action, fields: { manifest: appManifest(name, callback, request.args.workflows === true) }, keep: { owner, workflows: request.args.workflows === true } },
  };
}

/** github.app_convert: GitHub's code for the new App's key (once), the App's owner the one kept; sealed, the mode `app`. */
export async function appConvert(request: OpRequest, context: OpContext): Promise<Answer> {
  const code = str(request.args.code);
  const kept = (request.args.kept ?? {}) as { owner?: unknown };
  if (!CODE_SHAPE.test(code)) return refused("the code GitHub sent back is not a manifest code");
  if (str(kept.owner) === "") return refused("the hand-off kept no owner to compare the new App's with: nothing was sealed. Delete the new App in your GitHub settings and create it again from the page");
  const sealed = await keyKept(request, context);
  if (sealed !== null) {
    return refused(`GitHub has made the App, but ${sealed.why}. Nothing was sealed. Delete the new App in your GitHub settings (Developer settings > GitHub Apps)`);
  }
  const res = await rest({ url: `${context.api}/app-manifests/${code}/conversions`, method: "POST", timeoutMs: REQUEST_TIMEOUT_MS });
  if (res.answered && res.status !== 201 && res.status !== 200) return refused(`GitHub did not hand over the new App (HTTP ${res.status})`);
  let doc: { id?: unknown; slug?: unknown; html_url?: unknown; owner?: { login?: unknown }; pem?: unknown };
  try {
    if (!res.answered || res.text === null) throw new Error("no answer");
    doc = JSON.parse(res.text) as typeof doc;
  } catch {
    return refused("GitHub did not hand over the new App (no usable answer)");
  }
  const id = typeof doc.id === "number" && Number.isSafeInteger(doc.id) && doc.id > 0 ? doc.id : 0;
  const slug = str(doc.slug);
  const pem = str(doc.pem).trim();
  if (id === 0 || !SLUG_SHAPE.test(slug) || pem === "") return refused("GitHub's answer has no usable App");
  const owner = str(doc.owner?.login);
  const want = str(kept.owner);
  if (owner.toLowerCase() !== want.toLowerCase()) {
    return refused(`the App ${slug} was created under ${owner}, but the box's repositories belong to ${want}: a private App installs only on its owner. ` +
      `Delete it (${str(doc.html_url)}, Advanced) and start again signed in to GitHub as ${want}; nothing was sealed`);
  }
  const credential = `app_id=${id}\n${pem}\n`;
  try {
    parseAppCredential(credential);
  } catch (error) {
    return refused(`GitHub's key for the App ${slug} does not read: ${messageOf(error)}`);
  }
  return {
    result: { app_id: id, slug, owner, login: `${slug}[bot]`, install_url: `${GITHUB_WEB}/apps/${slug}/installations/new`, mode: "app" },
    seal: { [APP_KEY]: credential },
    set: { auth: "app" },
  };
}
