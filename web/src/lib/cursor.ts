import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useEffect } from "react";

export function useCursorRows<TItem, TPage extends { next: string | null }>(options: {
  queryKey: readonly unknown[];
  fetchPage: (cursor: string | undefined) => Promise<TPage>;
  items: (page: TPage) => TItem[];
  firstCursor?: string | undefined;
  refetchInterval?: number | false;
  /** False for a list that does not change under the reader: a refocused tab does not re-read every page. */
  refetchOnWindowFocus?: boolean;
  enabled?: boolean;
  loadAll?: boolean;
}) {
  const { queryKey, fetchPage, items, firstCursor, refetchInterval, refetchOnWindowFocus, enabled = true, loadAll = false } = options;
  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => fetchPage(pageParam),
    enabled,
    initialPageParam: firstCursor,
    placeholderData: keepPreviousData,
    getNextPageParam: (last: TPage) => last.next ?? undefined,
    ...(refetchOnWindowFocus !== undefined ? { refetchOnWindowFocus } : {}),
    ...(refetchInterval !== undefined ? { refetchInterval } : {}),
  });
  const { hasNextPage, isFetchingNextPage, isPlaceholderData, isError, fetchNextPage } = query;
  const hasMore = hasNextPage && !isPlaceholderData;
  useEffect(() => {
    // not while the query is in error: a failed page ends a fetch, which would start the next at once, forever, for a
    // box that is down; the poll's next successful read clears the error and following resumes
    if (loadAll && hasMore && !isFetchingNextPage && !isError) void fetchNextPage();
  }, [loadAll, hasMore, isFetchingNextPage, isError, fetchNextPage]);
  const rows = (query.data?.pages ?? []).flatMap(items);
  return {
    rows,
    hasMore,
    loadMore: () => {
      if (hasMore) void fetchNextPage();
    },
    loadingMore: isFetchingNextPage,
    loading: enabled && query.isPending,
    stale: isPlaceholderData,
    error: query.error,
    refetch: () => void query.refetch(),
  };
}
