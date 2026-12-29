package box

// SeededConfig: providers and harness's models from the test build's seed (providers, model, small_model). With no
// harness ("") the models have no place, so it holds none: no extension is made for them.
func SeededConfig(seed, model, small, harness string) any {
	in := NewObject()
	if seed != "" {
		if doc, err := ParseDoc([]byte(seed)); err == nil {
			if o, ok := doc.(*Object); ok {
				in = o
			}
		}
	}
	if model == "" {
		model, _ = field(in, "model").(string)
	}
	if small == "" {
		small, _ = field(in, "small_model").(string)
	}
	cfg := NewObject()
	if p := field(in, "providers"); p != nil {
		cfg.Set("providers", p)
	}
	models := NewObject()
	if model != "" {
		models.Set("default", model)
	}
	if small != "" {
		models.Set("small", small)
	}
	if len(models.Keys()) > 0 && harness != "" {
		block, exts := NewObject(), NewObject()
		block.Set("models", models)
		exts.Set(harness, block)
		cfg.Set("extensions", exts)
	}
	return cfg
}
