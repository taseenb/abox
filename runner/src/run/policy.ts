/**
 * The security-sensitive paths (the CI and ownership files): a change to one waits for a person's approval before the
 * push, as a code host may run a changed CI file as soon as its branch is there. And the high-risk paths, which
 * a change is flagged for.
 *
 * The protected paths' dialect (the core's and a repo host's `health.protected`): a path relative to the repository's
 * root; one ending in `/` is that directory and all under it; `*` is any characters within one segment, `**` any
 * segments; anything else is matched exactly.
 */

/** The core's: the CI files of GitHub, GitLab, Forgejo, Gitea, Woodpecker, CircleCI, Travis CI, Jenkins and Azure Pipelines, and the ownership files. */
export const CORE_PROTECTED: readonly string[] = [
  ".github/workflows/",
  ".github/actions/",
  "CODEOWNERS",
  ".github/CODEOWNERS",
  "docs/CODEOWNERS",
  ".gitlab-ci.yml",
  ".gitlab/",
  ".forgejo/workflows/",
  ".gitea/workflows/",
  ".woodpecker/",
  ".woodpecker.yml",
  ".woodpecker.yaml",
  ".circleci/",
  ".travis.yml",
  "**/Jenkinsfile",
  "azure-pipelines*.yml",
  ".azure-pipelines/",
];

/** The core's protected paths and the repo host's (`extra`, its health's), each once. */
function protectedPaths(extra: readonly string[] = []): string[] {
  return [...new Set([...CORE_PROTECTED, ...extra])];
}

/** The protected paths as a prompt lists them (`{{PROTECTED}}`): each in backticks, comma-separated. */
export function protectedList(extra: readonly string[] = []): string {
  return protectedPaths(extra)
    .map((glob) => `\`${glob}\``)
    .join(", ");
}

const compiled = new Map<string, RegExp>();

function globPattern(glob: string): RegExp {
  let pattern = compiled.get(glob);
  if (pattern) return pattern;
  const dir = glob.endsWith("/");
  const segments = (dir ? glob.slice(0, -1) : glob).split("/");
  let body = "";
  segments.forEach((segment, i) => {
    const last = i === segments.length - 1;
    if (segment === "**") body += last ? ".*" : "(?:[^/]+/)*";
    else body += segment.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/\*/g, "[^/]*") + (last ? "" : "/");
  });
  pattern = new RegExp(`^${body}${dir ? "/" : "$"}`);
  compiled.set(glob, pattern);
  return pattern;
}

export function isGuardedPath(path: string, extra: readonly string[] = []): boolean {
  return protectedPaths(extra).some((glob) => globPattern(glob).test(path));
}

/**
 * A symbolic link where the host would read CI or ownership through it: a protected path itself, a directory one lies
 * under (`.gitlab`, `.github`), anything under `.github` or `docs`, or a file named CODEOWNERS.
 */
export function isProtectedLink(path: string, extra: readonly string[] = []): boolean {
  if (/^(?:\.github|docs)(?:\/|$)/.test(path) || /(?:^|\/)CODEOWNERS$/.test(path)) return true;
  return protectedPaths(extra).some((glob) => globPattern(glob).test(path) || globPattern(glob).test(`${path}/`) || glob.startsWith(`${path}/`));
}

const HIGH_RISK_PATHS = [
  /(^|\/)(package\.json|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|npm-shrinkwrap\.json)$/,
  /(^|\/)(Cargo\.toml|Cargo\.lock|go\.mod|go\.sum|Gemfile|Gemfile\.lock|composer\.json|composer\.lock)$/,
  /(^|\/)(requirements[^/]*\.txt|pyproject\.toml|poetry\.lock|Pipfile|Pipfile\.lock)$/,
  /(^|\/)(Dockerfile|docker-compose[^/]*\.ya?ml|compose\.ya?ml)$/,
  /(^|\/)(release|deploy|deployment|publish)[^/]*$/,
];

export function highRiskPaths(paths: string[]): string[] {
  return paths.filter((path) => HIGH_RISK_PATHS.some((pattern) => pattern.test(path)));
}
