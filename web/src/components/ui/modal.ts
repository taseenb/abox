/** What Tab stops at: enabled controls, links and anything with a tab index of its own. */
const TABBABLE =
  'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** The panel is the topmost modal: the last `aria-modal` in the document (each opens in a portal at the end of `<body>`). */
export function topmost(panel: HTMLElement | null): boolean {
  const modals = document.querySelectorAll('[aria-modal="true"]');
  return panel !== null && modals[modals.length - 1] === panel;
}

/**
 * A modal's Tab (Dialog, Sheet): Tab from the panel's last control goes to its first, Shift+Tab from its first
 * (or from the panel itself, where focus goes on open) to its last, and focus outside it comes back in, so the keyboard
 * never reaches the page behind the backdrop. Only the topmost modal (the last `aria-modal` in the document: each opens
 * in a portal at the end of `<body>`) holds Tab, and a key that a control inside already handled is left alone.
 */
export function holdTab(panel: HTMLElement | null, event: KeyboardEvent) {
  if (event.key !== "Tab" || event.defaultPrevented || panel === null) return;
  if (!topmost(panel)) return;
  const stops = [...panel.querySelectorAll<HTMLElement>(TABBABLE)].filter((el) => el.closest("[inert]") === null);
  const first = stops[0];
  const last = stops[stops.length - 1];
  if (first === undefined || last === undefined) {
    event.preventDefault();
    panel.focus();
    return;
  }
  const active = document.activeElement;
  const inside = active !== null && active !== panel && panel.contains(active);
  if (event.shiftKey ? !inside || active === first : !inside || active === last) {
    event.preventDefault();
    (event.shiftKey ? last : first).focus();
  }
}
