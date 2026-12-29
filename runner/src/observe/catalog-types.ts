// The model catalog as catalog.models answers it (cli/internal/box ModelCatalog): the harness's page, the box's word on each provider.

export interface CatalogProvider {
  id: string;
  name: string;
  env_names: string[];
  one_key: boolean;
  openai_style: boolean;
  custom?: boolean;
  key_sealed: boolean;
  /** The harness runs this provider on its own sign-in: no key needed (sealing one moves the box to per-token billing). */
  sign_in?: boolean;
  testable: boolean;
  used_by: string[];
}

export interface CatalogModel {
  ref: string;
  provider: string;
  name: string;
  cost: { input: number; output: number } | null;
  context: number | null;
  output: number | null;
  tools: boolean | null;
  variants: string[];
  default_variant?: string;
  aliases?: string[];
  also?: string[];
}

export interface OpModelCatalog {
  v: number;
  source: string;
  built_at: string;
  providers: CatalogProvider[];
  models: CatalogModel[];
  /** The following page's cursor (catalog.models' `cursor`); absent at the end. */
  next?: string;
}
