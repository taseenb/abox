/**
 * A per-repository mutex: `fetch --prune` must not race another run's `update-ref` or `push` on the same refs. Held per
 * git process; a sequence is not atomic, and need not be (each run has its own branch).
 */
export class RepoLocks {
  private readonly tails = new Map<string, Promise<void>>();

  async run<T>(repo: string | null, fn: () => Promise<T>): Promise<T> {
    if (repo === null) return fn();
    const previous = this.tails.get(repo) ?? Promise.resolve();
    let release!: () => void;
    const mine = new Promise<void>((resolve) => {
      release = resolve;
    });
    const tail = previous.then(() => mine);
    this.tails.set(repo, tail);
    await previous;
    try {
      return await fn();
    } finally {
      release();
      if (this.tails.get(repo) === tail) this.tails.delete(repo);
    }
  }
}
