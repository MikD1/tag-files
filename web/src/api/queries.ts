import {CancelledError,QueryClient,queryOptions} from '@tanstack/react-query';
import {api,unwrap} from './client';
import {apiFilter,isGroupedLibrary,pageSize,positiveID,type LibraryState} from '../catalog/url';
export const queryClient=new QueryClient({defaultOptions:{queries:{staleTime:15_000,retry:1,refetchOnWindowFocus:false},mutations:{retry:false}}});
// A route loader can still be fetching its first page without any observers.
// Invalidation alone would let that older response become fresh on arrival.
const resultVersions = new WeakMap<QueryClient, number>();
export function libraryQuery(state: LibraryState) {
  const grouped = isGroupedLibrary(state);
  const query = apiFilter(state);
  return queryOptions({
    queryKey: [grouped ? 'library' : 'items', query],
    queryFn: async ({ signal, client }) => {
      for (;;) {
        const version = resultVersions.get(client);
        const page = grouped
          ? unwrap(await api.GET('/api/v1/library', { params: { query }, signal }))
          : unwrap(await api.GET('/api/v1/items', { params: { query }, signal }));
        signal.throwIfAborted();
        if (resultVersions.get(client) === version) return page;
      }
    },
    retry: false,
  });
}
export const historyQuery = (page: number) => queryOptions({
  queryKey: ['history', page],
  staleTime: 0,
  refetchOnMount: false,
  retryOnMount: false,
  refetchOnWindowFocus: true,
  queryFn: async ({ signal }) => unwrap(await api.GET('/api/v1/history', { params: { query: { page, pageSize } }, signal })),
  retry: false,
});
// Have rows ready for scroll restoration. The page handles errors and manual retries.
export async function loadHistory(request: Request, client = queryClient) {
  const page = positiveID(new URL(request.url).searchParams.get('page')) ?? 1;
  while (!request.signal.aborted) {
    try {
      return { page, rows: await client.query(historyQuery(page)) };
    } catch (error) {
      // Recording a view can reset the cache while Back is loading this page.
      if (!(error instanceof CancelledError)) break;
    }
  }
  return { page, rows: undefined };
}
export const itemQuery=(id:number)=>queryOptions({queryKey:['item',id],queryFn:async({signal})=>unwrap(await api.GET('/api/v1/items/{id}',{params:{path:{id}},signal}))});
export const tagsQuery=queryOptions({queryKey:['tags'],queryFn:async({signal})=>unwrap(await api.GET('/api/v1/tags',{signal}))});
export const collectionsQuery=queryOptions({queryKey:['collections'],queryFn:async({signal})=>unwrap(await api.GET('/api/v1/collections',{signal}))});
export const categoriesQuery=queryOptions({queryKey:['categories'],queryFn:async({signal})=>unwrap(await api.GET('/api/v1/categories',{signal}))});
export function invalidateResults(client: QueryClient) {
  resultVersions.set(client, (resultVersions.get(client) ?? 0) + 1);
  return Promise.all(['items', 'library'].map(key => client.invalidateQueries({ queryKey: [key] })));
}
export async function invalidateLibrary(client = queryClient, { resetHistory = true } = {}) {
  const keys = ['item', 'collections', 'tags', 'categories', 'tag-statistics'];
  const updates = keys.map(key => client.invalidateQueries({ queryKey: [key] }));
  if (resetHistory) updates.push(client.resetQueries({ queryKey: ['history'] }));
  await Promise.all([invalidateResults(client), ...updates]);
}
