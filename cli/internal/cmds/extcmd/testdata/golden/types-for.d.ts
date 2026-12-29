
// Extension kinds's own types, from its extension.json (abox ext types --for DIR): run it again after changing the manifest.
declare module "abox:ext" {
  /** The extension's options (ctx.options); one with a default is always set. */
  export interface Options {
    /** Given whole or not at all. */
    db?: {
      /** Required when db is given. */
      host: string;
      /** Optional. */
      port?: number;
    };
    /** The greeting (set: it has a default). */
    greeting: string;
    /** An enum of strings. */
    level: "low" | "high";
    /** Who, when given. */
    name?: string;
    /** An unknown type. */
    "odd-key"?: unknown;
    /** Always set: size has a default. */
    pool: {
      /** Required when given, absent when only the default is set. */
      name?: string;
      /** *\/ ends no comment. */
      size: number;
    };
    /** A port. */
    port: number;
    /** How many times. */
    retries?: number;
    /** An enum of numbers. */
    size?: 1 | 2.5;
    /** A list. */
    tags?: unknown[];
    /** Say more. */
    verbose?: boolean;
  }

  /** ops.deploy_app's arguments, each optional. */
  export interface DeployAppArgs {
    /** A number. */
    count?: number;
    /** A boolean. */
    dry?: boolean;
    /** An enum argument. */
    env?: "dev" | "prod";
    /** A secret is a string. */
    token?: string;
  }

  /** ops.hello's arguments, each optional. */
  export interface HelloArgs {
    /** Who to greet. */
    name?: string;
  }

  /** ops.status's arguments, each optional. */
  export interface StatusArgs {}

  /** The entry's ops: extension.json's with no command. */
  export interface Ops {
    deploy_app: Op<DeployAppArgs, Options>;
    hello: Op<HelloArgs, Options>;
    status: Op<StatusArgs, Options>;
  }

  /** The entry's services: extension.json's with no command. */
  export interface Services {
    beat: Service<Options>;
  }

  /** The entry's checks: extension.json's with no command. */
  export interface Checks {
    ready: Check<Options>;
  }
}
