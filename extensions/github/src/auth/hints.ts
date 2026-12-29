/**
 * Every GitHub-credential fix the extension gives, in one table. Each hint is its own sentence and names a command
 * that works where it is read: `sudo abox github …` on the box (the client's relay turns `sudo abox` into `abox`), or
 * `timedatectl` for the clock. The kinds of the failures that carry them (`auth`, `forbidden`, …) are not here: the
 * core reads the kind, never the words.
 */
export const HINTS = {
  /** No credential sealed for the mode (either mode): the setup connects it. */
  notConnected: "The box is not connected to GitHub yet. Run sudo abox github setup to connect it.",
  /** GitHub refused the token (401). */
  tokenRejected: "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.",
  /** A classic token without the repo scope. */
  tokenNoScope: "The token has no repo scope. Run sudo abox github token to replace it with one that has the repo scope.",
  /** Rotation, said after a token's expiry. */
  tokenRotate: "Run sudo abox github token to replace the token.",
  /** GitHub refused the App key (401 without the clock's words). */
  appKeyRejected: "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.",
  /** The sealed App key does not read (GitHub was not asked). */
  appKeyUnread: "The box cannot read its App key. Run sudo abox github app to give a new key.",
  /** A 401 naming the JWT's `iat` or `exp`: the box's clock, not the key. */
  clock: "The box's clock is off by more than a minute, so GitHub refuses the App's token. Check it with timedatectl.",
  /** `use mode=token` with no token sealed. */
  useNoToken: "The box has no token to switch to. Run sudo abox github token to add one.",
  /** `use mode=app` with no App key sealed. */
  useNoAppKey: "The box has no App key to switch to. Run sudo abox github app to add one, or sudo abox github setup to create an App.",
  /** A read of the App (app_reach) with no App key sealed. */
  noAppKey: "Run sudo abox github app to give the box an App's key, or sudo abox github setup to create an App.",
  /** The token's account owns a configured repository: the box needs an identity of its own. */
  ownIdentity: "Run sudo abox github setup to give the box its own GitHub App.",
  /** The App key GitHub still accepts, and a new App asked for: a new key of the same App is the fix. */
  appKeyWorks: "Run sudo abox github app to give the same App a new key, or sudo abox github token to switch to a token first.",
  /** Where to see a credential's state and every repository's access. */
  view: "Run sudo abox github to see the box's GitHub connection.",
} as const;

