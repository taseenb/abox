import { useCallback, useMemo } from "react";

import { navigateTo, useLocation, type NavigateOptions } from "./router";

/** A value equal to its default (or empty) is not written, so the common view has a clean URL. */

export type UrlState<K extends string> = Record<K, string>;

export function parseQuery<K extends string>(search: string, defaults: UrlState<K>): UrlState<K> {
  const params = new URLSearchParams(search);
  const state = { ...defaults };
  for (const key of Object.keys(defaults) as K[]) {
    const value = params.get(key);
    if (value !== null && value !== "") state[key] = value;
  }
  return state;
}

export function buildQuery<K extends string>(state: UrlState<K>, defaults: UrlState<K>): string {
  const params = new URLSearchParams();
  for (const key of Object.keys(defaults) as K[]) {
    const value = state[key];
    if (value !== "" && value !== defaults[key]) params.set(key, value);
  }
  const text = params.toString();
  return text === "" ? "" : `?${text}`;
}

/** For a control that applies at once: replaces the history entry (a year typed is a change per digit; Back would
 * step through each). A submitted form pushes. */
export const APPLIED_AT_ONCE: NavigateOptions = { replace: true };

export function useUrlState<K extends string>(defaults: UrlState<K>): [UrlState<K>, (patch: Partial<UrlState<K>>, options?: NavigateOptions) => void] {
  const { pathname, search, hash } = useLocation();
  // `defaults` is a module constant at every call site: its keys are the schema, so it is not a reactive dependency
  const schema = useMemo(() => defaults, []); // eslint-disable-line react-hooks/exhaustive-deps
  const state = useMemo(() => parseQuery(search, schema), [search, schema]);
  const set = useCallback(
    (patch: Partial<UrlState<K>>, options?: NavigateOptions) => {
      navigateTo(`${pathname}${buildQuery({ ...state, ...patch }, schema)}${hash}`, options);
    },
    [pathname, hash, state, schema],
  );
  return [state, set];
}
