/** The host of a link from the ledger or a task, null when it is no web address: an agent's account can write the file, so
 * a link is drawn only to an https page, and says where it goes. */
export const webHost = (value: string): string | null => /^https:\/\/([^\s/]+)\//.exec(value)?.[1] ?? null;
