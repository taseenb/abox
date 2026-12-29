
// Extension hello's own types, from its extension.json (abox ext types --for DIR): run it again after changing the manifest.
declare module "abox:ext" {
  /** The extension's options (ctx.options); one with a default is always set. */
  export interface Options {
    /** The git server's https:// URL: a repository's remote is SLUG.git after it. */
    remote_base: string;
  }

  /** ops.hello's arguments, each optional. */
  export interface HelloArgs {
    /** Who to greet (world when absent). */
    name?: string;
  }

  /** The entry's ops: extension.json's with no command. */
  export interface Ops {
    hello: Op<HelloArgs, Options>;
  }

  /** The entry's services: extension.json's with no command. */
  export interface Services {
    heartbeat: Service<Options>;
  }

  /** The entry's checks: extension.json's with no command. */
  export interface Checks {
    heartbeat: Check<Options>;
  }
}
