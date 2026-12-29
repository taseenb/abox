// A test's model choice in the configuration's shape: providers at the root, the models in the active
// harness's option (extensions.opencode.models: default, small, roles). Given flat: `providers`, `model`, `small_model`, `roles`.
export function modelsConfig(given: Record<string, unknown>): Record<string, unknown> {
  const { providers, model, small_model: small, roles } = given;
  const models = Object.fromEntries(Object.entries({ default: model, small, roles }).filter(([, v]) => v !== undefined));
  return {
    ...(providers === undefined ? {} : { providers }),
    ...(Object.keys(models).length === 0 ? {} : { extensions: { opencode: { models } } }),
  };
}
