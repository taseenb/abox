// The stub third harness's entry: its render, the whole configuration as content, which the core writes
// into the harness's config folder with no code of its own for this harness. With the admin's tree in the request
// its validator (a note without a title line is a problem) and what only it knows: its own piece for the
// listing, a reserved name, a hint for a word that is no kind.
export function render(request: {
  harness: string;
  admin?: { root: string; entries: { path: string; kind: string; content?: string }[] };
}): {
  files: Record<string, string>;
  problems: string[];
  notes: string[];
  admin?: { rows: { kind: string; name: string; origin: string }[]; reserved: Record<string, string[]>; hints: Record<string, string> };
} {
  const files = { "stub.json": JSON.stringify({ harness: request.harness }) + "\n" };
  if (!request.admin) return { files, problems: [], notes: [] };
  // a note saying "smoke: refuse" passes the render but goes into the config, which the smoke refuses
  if (request.admin.entries.some((e) => e.kind === "file" && /^smoke: refuse$/m.test(e.content ?? ""))) {
    files["stub.json"] = JSON.stringify({ harness: request.harness, refuse: true }) + "\n";
  }
  const problems = request.admin.entries
    .filter((e) => e.kind === "file" && e.path.startsWith("notes/") && !/^title: /m.test(e.content ?? ""))
    .map((e) => `${request.admin?.root}/${e.path}: a note needs a title line`);
  return { files, problems, notes: [], admin: { rows: [{ kind: "note", name: "welcome", origin: "stubharness" }],
    reserved: { note: ["welcome"] }, hints: { page: "the stub keeps no pages: write a note" } } };
}

// its smoke: a config the render marked to refuse is a problem, as a harness's schema check would say.
export function smoke(request: { files: Record<string, string> }): { problems: string[]; notes: string[] } {
  const refused = JSON.parse(request.files["stub.json"] ?? "{}").refuse === true;
  return { problems: refused ? ["stub.json: refused by the smoke"] : [], notes: [] };
}
