# Adding a repository

abox runs its agents on the repositories you list. Adding one takes **one command** on the box, and the agents pick it up at the next `config sync`, *without* a restart of anything _else_.

## Steps

1. Add the repository with its base branch:
   ```sh
   sudo abox repos add octo/hello --base main --test "npm test" --setup "npm ci" --timeout 60
   ```
2. Check the box with `abox doctor`; a long line in a list item wraps under its text with a hanging indent, as here.
3. Comment `/abox` on an issue.

- Bullets nest by indentation:
  - a nested item, its text long enough to wrap onto a second line at sixty columns
    * and a third level
- Back at the first level, with [the guide](https://example.test/guide) and ![a picture](https://example.test/p.png).

### Notes

> **Note:** the box reads `~/.abox/config.json`; a quote wraps
> behind its bar like any paragraph.

| Key | What |
|---|---|
| `limits.max_fix_loops` | review rounds |

---

Text as written: snake_case_name, 2 * 3 * 4, an unclosed **marker, \*escaped\*, a link to itself [https://example.test](https://example.test).

~~~
	tab-indented code stays as it is, never wrapped, however long the line happens to be in this block
~~~
