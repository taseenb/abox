import { useEffect } from "react";

import { useBox } from "./box";

const SITE = "abox";

export function useTitle(page: string): void {
  const { name } = useBox();
  useEffect(() => {
    document.title = [page, name, SITE].filter((part) => part !== null && part !== "").join(" · ");
  }, [page, name]);
}
