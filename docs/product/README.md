# Product

Tag Files is a single-user photo and video library that runs on the owner's
machine and is used in a browser on the same machine. Media are organized with
tags, collections and categories. Each item can belong to one collection. The
interface is English and always dark. Items have no titles or file names in the
UI: the content and its tags are the focus.

## Pages

| Route | Page |
|---|---|
| `/library` (`/` redirects here) | Grid or list of collections and files with search, type filter and sort |
| `/history` | Recently viewed photos and videos |
| `/content/:id` | Viewer for one item |
| `/uploads` | Queue of unfinished and failed uploads |
| `/tags` | Tags with usage statistics; create and rename |
| `/collections` | Top-level collections and name search at every depth |
| `/categories` | Create, edit and delete categories |

The API uses `kind=Image` for photos, `/items/{id}` for the viewer and
`/items/{id}/similar` for Similar.

## Library

- The URL holds the state: `q`, `photos=1`, `videos=1`, `sort`, `page`, `seed`,
  `collectionId`, `categoryId`. When a category is selected, the API filters by
  its stored query and media kind.
- General browsing shows standalone files and one card per collection at any
  depth with at least one matching direct file. Photos and Videos filter the
  files before grouping. Each card counts direct matches and uses the oldest
  match for its cover. Open it to see the collection with the same filters and
  sort on page one.
- Tag searches, categories and open collections list individual files. Each
  page holds up to 300 results in grid or list view. Choose from seven grid
  densities. List view supports multi-select and bulk editing of 1–500 files.
  Collection cards cannot be selected.
- Sort by upload date, video duration or view count in either direction. A
  collection takes the position of its first match in that order. Random
  shuffles whole cards and saves a seed in the URL so returning keeps the order.
  A new random search or a link without a seed gets a new one.
- View counts appear in the viewer and can be used to sort the library.
  The library has no favorites filter.
- Search syntax and rules: [search](search.md).

## History

Open **History** in the sidebar to find a photo or video you have viewed.
Thumbnails are the same size as in Library list view. The local date and time
of the last view appear beside the thumbnail or below it on narrow screens.
History shows up to 300 items per page and includes earlier views with a
recorded timestamp.

The viewer records a view after three seconds. Viewing the same item again
moves its row to the top. Browsing previews leaves the order intact.
Background uploads finish without interrupting the list or losing your scroll position.

## Items

- Each item has a media kind, tags, at most one collection, a favorite flag and
  a view count. Videos can also have a duration.
- Only the tag set and the collection can be edited. The editor picks existing
  tags. Saving checks the item version; a stale edit is refused and must be
  reloaded.
- Favorite is toggled in the viewer.
- Deleting an item is permanent: it disappears at once, then its media are
  removed in the background. There is no trash or undo.

## Tags

- Tags can be created and renamed; they cannot be deleted or merged.
- Names are 1–50 Unicode letters, decimal digits or hyphens. They are case
  sensitive, not normalized, and may repeat: tags are identified by ID.
- Renaming a tag keeps every category that uses it and updates their query
  text. Creating a tag makes matching unresolved category terms use it.

## Collections

- Open a collection to see its path, immediate children and own files. Follow
  the path back up the tree. Empty collections stay accessible. Tag search
  within a collection shows matching direct files only.
- Each file belongs to at most one collection. Counts and covers use only
  direct files. The oldest ready file supplies the cover. A folder icon stands
  in when there is no poster.
- Choose a parent when creating or editing a collection. Moving a collection
  moves its entire branch and keeps links working. Names may repeat and can
  include slashes. The limit is 200 UTF-16 code units. Pickers show full paths
  and add IDs to distinguish identical paths.
- Deleting a collection moves its immediate children up one level. Its own
  files and pending uploads lose their assignment. All media survive.

## Categories

- A category has a name, a tag query and an optional media kind. The API
  exposes categories at `/api/v1/categories`. Opening a category in the library
  uses a URL such as `/library?categoryId=12`.
- The query is stored bound to tag IDs, so tag renames keep it working. Changing
  only the name or kind keeps the binding; editing the query text binds it again.
- A query term with no matching tag stays unresolved until a tag with that name
  is created.

## Viewer

- Opening an item from a list snapshots the list order for up to 20,000 items
  for 24 hours; previous/next follow that order and skip items that are no longer
  ready. In general Library browsing the arrows skip collection cards across
  all pages. Inside a collection they follow its direct files.
- When you open an item from Library or History in the same tab, **Back to
  results** and browser Back both restore the original page and scroll position.
  Browsing with the arrows counts as one visit. Browser Forward reopens the
  last item you reached.
- Opening a Similar or collection preview adds a step. Both Back buttons return
  to the preceding item. On a direct link or in a new tab, **Back to results**
  opens the linked results page or Library.
- When you open a History preview, including in a new browser tab, the viewer
  arrows keep the order from that moment. If History contains more than 20,000
  items, the arrows browse the page you opened. Returning to History shows the
  latest viewing order, even if the item you opened moved to the top.
- Photos support 25–400% zoom and display-only rotation. Use ←/→ to browse
  inline or in fullscreen. The current photo and its count stay visible until
  the next photo is ready. Escape leaves fullscreen at the current photo.
  Moving to a video opens its regular player.
- Each video opens with keyboard focus on the player. Space toggles playback,
  → seeks forward 5 seconds, ← seeks back 3 seconds, and ↑/↓ adjust the volume.
  Tab or click another control to use the keyboard there.
- Similar shows up to eight other ready items with exactly the same non-empty
  set of tags. Its heading opens a search for those tags. The collection
  preview shows up to four other members.
- The view count appears at the right end of the row with the previous and
  next arrows, including when it is zero. Each opening counts once after three
  seconds. For a photo, the timer starts when the image appears. Toggling
  fullscreen preserves that timer.

## Uploads

- **Add media** opens the file picker. Its arrow offers **Choose files** and,
  in supported browsers, **Choose folder**. Files can go to one existing
  collection. Add tags after upload.
- Choosing a folder previews the root name, parent, number of eligible files,
  new collections and skipped files. The browser uses file types and extensions
  as hints. The server verifies each photo or video. See the [media pipeline](../architecture/media-pipeline.md)
  for limits and conversions.
- The selected folder becomes a new collection at the top level or under the
  chosen parent. Each subfolder with eligible files anywhere below it becomes
  a nested collection. Each file goes into its immediate folder. The preview
  warns about a same-named sibling. Confirming creates a separate tree every
  time. Canceling the preview creates nothing.
- The browser checks all selected files before starting a folder import or
  sending a selection of more than 500 files. Keep the tab open during this
  check or start the selection again. Each batch sends up to 500 files to one
  destination.
- If an import stops, retry it in Uploads. After a reload, choose the original
  folder or files for the remaining batches. Submitted files resume individually.
  Canceling an import stops further submissions and keeps collections and files
  already added. Cancel submitted uploads individually.
- Upload progress follows the current stage. After transfer, the row shows when
  the server is waiting, verifying the upload, preparing media or saving it.
  Measured stages show bytes or video time and a percentage. Once enough progress
  is available, the row estimates the time left in that stage. The estimate
  appears below the amount so the controls stay in place as progress changes.
  Queue entries show elapsed time and automatic retries show a countdown.
- A finished upload disappears from the queue when its item appears in the library.
- After a reload or restart, choosing the same file again (same size and SHA-256)
  skips parts already stored. The browser stops resending saved commands after
  six days.
- Select an error row or use **View error details** to see the cause, suggested
  action and available diagnostics. Copy the upload, job or request ID to find
  the corresponding app logs. Server failures stay available after a reload and
  remain in the queue until retried or canceled. Any upload can be canceled.

## Preferences

Stored in the browser only: grid or list view (grid by default), density 1–7
(default 4), and whether the sidebar is open.

## Status

`/api/v1/system/status` reports versions, library ID, job counts and disk
capacity; no page shows it. Health endpoints are listed in
[operations](../operations/README.md#monitoring-and-logs).
