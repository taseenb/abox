# Third-party notices for `web/`

The abox web UI is our own code. It was started from a template once, and nothing is synchronised with it.

## The template: `satnaing/shadcn-admin`

- Repository: https://github.com/satnaing/shadcn-admin
- Commit used: `e16c87f213a5ba5e45964e9b67c792105ec74d26` (2026-06-11)
- Licence: MIT, `Copyright (c) 2024 Sat Naing` (text below)
- **What came from it:** the colour token set in `src/index.css` (the `oklch` values, adjusted for contrast, with status colours
  added) and the class lists of `Button`, `Card`, `Badge` and `Alert` in `src/components/ui`, which follow shadcn/ui's conventions.
  The layout, router, tables, charts, session gate, states and every other file were written for this project, with the template
  read as a reference.
- **The rule:** no upstream sync, no git submodule, no subtree. The template was never built or run here. A later change in the
  template reaches us only if a person reads it and decides to copy something, and then this file is updated.

### MIT License (shadcn-admin)

Copyright (c) 2024 Sat Naing

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## shadcn/ui

The component conventions (the `cva` variant lists, `cn()`, the CSS-variable theme) are those of shadcn/ui,
https://ui.shadcn.com, MIT, `Copyright (c) 2023 shadcn`. The licence text is the same MIT text as above with that holder.

## Packages that ship in the build

The build writes `dist/THIRD_PARTY_LICENSES.txt`: the own licence file of every package that is in the bundle, read from the
lockfile by `scripts/licenses.mjs`. Today that is React, React DOM, scheduler, TanStack Query (and its core),
class-variance-authority (Apache-2.0), clsx, tailwind-merge, lucide-react (ISC, with MIT portions) and the base styles of Tailwind CSS.
Radix UI (MIT) joins the list when a view uses a primitive of it (`ALLOWED_DEPS`).
