import {useEffect,useRef,useState,type CSSProperties} from 'react';
import {Link,useLocation,useNavigate} from 'react-router';
import {Menu} from '@mantine/core';
import {useQuery} from '@tanstack/react-query';
import {errorMessage,type Schema} from '../api/client';
import {itemsQuery,queryClient,collectionsQuery,categoriesQuery} from '../api/queries';
import {readLibrary,libraryURL,navigationFilter,type LibraryState} from './url';
import {MediaLink} from './MediaLink';
import {ResultPages} from './ResultPages';
import {mediaName} from '../viewer/labels';
import {MetadataEditor} from './MetadataEditor';
import {Button} from '../components/Button';
import {Icon,type IconName} from '../components/Icon';
import type {Preferences} from '../preferences';

const sorts:[Schema<'Sort'>,string,IconName][]=[['UploadedDesc','Uploaded ↓','history'],['UploadedAsc','Uploaded ↑','history'],['VideoDurationDesc','Duration ↓','clock'],['VideoDurationAsc','Duration ↑','clock'],['ViewCountDesc','Views ↓','eye'],['ViewCountAsc','Views ↑','eye'],['Random','Random','shuffle']];
const defaultState=()=>readLibrary(new URL('/library',location.origin));
export function LibraryPage({preferences,onPreferences}:{preferences:Preferences;onPreferences:(p:Preferences)=>void}){
 const loc=useLocation();const state=readLibrary(new URL(loc.pathname+loc.search,location.origin));
 return <Library key={loc.key} restoreFocus={(loc.state as {restoreItemFocus?:number}|null)?.restoreItemFocus} state={state} preferences={preferences} onPreferences={onPreferences}/>;
}
function Library({state,preferences,onPreferences,restoreFocus}:{restoreFocus?:number|undefined;state:LibraryState;preferences:Preferences;onPreferences:(p:Preferences)=>void}){
 const result=useQuery(itemsQuery(state));const collections=useQuery(collectionsQuery);const categories=useQuery({...categoriesQuery,enabled:state.categoryId!==undefined});const navigate=useNavigate();
 const activeCategory=categories.data?.find(category=>category.id===state.categoryId);
 const [draft,setDraft]=useState<string|null>(null),[error,setError]=useState(''),[pending,setPending]=useState(false),[selected,setSelected]=useState<number[]>([]),[editing,setEditing]=useState<Schema<'Item'>[]|null>(null);
 const queryDraft=draft??activeCategory?.queryText??state.q;
 const focusRestored=useRef(false);const data=result.data;
 useEffect(()=>{if(data&&restoreFocus!==undefined&&!focusRestored.current){focusRestored.current=true;(document.querySelector<HTMLAnchorElement>(`a[data-item-id="${restoreFocus}"]`)??document.getElementById('workspace'))?.focus({preventScroll:true});}},[restoreFocus,data]);
 const effective={...state,photos:activeCategory?activeCategory.mediaKind==='Image':state.photos,videos:activeCategory?activeCategory.mediaKind==='Video':state.videos,seed:data?.seed??state.seed};const origin=libraryURL(effective);
 const source={origin,...navigationFilter(effective)};
 const chosen=sorts.find(s=>s[0]===state.sort)!;
 async function search(patch:Partial<LibraryState>={},clearFilters=false){
  const next={...effective,...patch,page:patch.page??1};
  if(patch.q!==undefined&&(patch.q!==activeCategory?.queryText||patch.photos!==undefined||patch.videos!==undefined))delete next.categoryId;
  if(clearFilters){delete next.collectionId;delete next.categoryId;next.photos=false;next.videos=false;}
  if(next.sort==='Random'&&patch.page===undefined)next.seed=crypto.randomUUID();
  setPending(true);setError('');
  try{await queryClient.fetchQuery(itemsQuery(next));await navigate(libraryURL(next));}catch(err){setError(errorMessage(err));}finally{setPending(false);}
 }
 const pageItems=data?.items??[];
 return <>
  <h1 className={state.collectionId!==undefined||state.categoryId!==undefined?'context-title':'sr-only'}>{state.collectionId!==undefined?collections.data?.find(c=>c.id===state.collectionId)?.name??'Collection':state.categoryId!==undefined?activeCategory?.name??'Category':'Library'}</h1>
  <section className="search-toolbar" aria-label="Search and filters">
   <form className="search-box" role="search" onSubmit={e=>{e.preventDefault();void search({q:queryDraft});}}><Button type="submit" icon="search" label="Search" disabled={pending||state.categoryId!==undefined&&!activeCategory}/><input type="text" aria-label="Search by tags" placeholder="Search by tags" autoComplete="off" spellCheck={false} value={queryDraft} onChange={e=>setDraft(e.target.value)} aria-invalid={!!error} aria-describedby={error?'query-error':undefined}/><div className="search-actions"><div role="group" aria-label="Media types" className="filters"><Button label="Photos" icon="image" aria-pressed={effective.photos} disabled={state.categoryId!==undefined&&!activeCategory} onClick={()=>{void search({q:queryDraft,photos:!effective.photos});}}/><Button label="Videos" icon="video" aria-pressed={effective.videos} disabled={state.categoryId!==undefined&&!activeCategory} onClick={()=>{void search({q:queryDraft,videos:!effective.videos});}}/></div>
   <Menu width={190} position="bottom-end"><Menu.Target><button type="button" className="button ghost icon-button" aria-label={`Sort: ${chosen[1]}`} title={`Sort: ${chosen[1]}`}><Icon name="sort"/></button></Menu.Target><Menu.Dropdown className="production-options">{sorts.map(([sort,label,icon])=><Menu.Item key={sort} role="menuitemradio" aria-checked={sort===state.sort} leftSection={<Icon name={icon}/>} onClick={()=>{void search({sort});}}>{label}</Menu.Item>)}</Menu.Dropdown></Menu>
   <Button label="Clear search" icon="close" onClick={()=>{setDraft('');void search({q:''},true);}}/></div></form>
   <div className="library-view-controls">{preferences.view==='grid'&&<div className="density-control" role="group" aria-label="Thumbnail size"><Button icon="plus" label="Larger thumbnails" className="ghost icon-button" disabled={preferences.density<=1} onClick={()=>onPreferences({...preferences,density:preferences.density-1})}/><Button icon="minus" label="Smaller thumbnails" className="ghost icon-button" disabled={preferences.density>=7} onClick={()=>onPreferences({...preferences,density:preferences.density+1})}/></div>}<div className="view-switch" role="group" aria-label="Library view">{(['grid','list'] as const).map(view=><Button key={view} icon={view} label={view==='grid'?'Grid view':'List view'} className="ghost icon-button" aria-pressed={preferences.view===view} onClick={()=>{setSelected([]);onPreferences({...preferences,view});}}/>)}</div></div>
  </section>
  {(error||result.error)&&<p className="form-error" id="query-error" role="alert">{error||errorMessage(result.error)}</p>}
  {preferences.view==='list'&&selected.length>0&&<div className="selection-toolbar"><span>{selected.length} selected</span><Button icon="edit" className="small secondary" onClick={()=>setEditing(pageItems.filter(i=>selected.includes(i.id)))}>Edit selected</Button><Button className="small ghost" onClick={()=>setSelected([])}>Clear selection</Button></div>}
  {result.isPending?<p role="status">Loading…</p>:pageItems.length===0?<section className="empty-state"><Icon name="search"/><h2>{state.q?'No results':'No media yet'}</h2>{state.q?<Button onClick={()=>{setDraft('');void search({q:''},true);}}>Clear search</Button>:<Link to="/uploads" className="button primary">Upload media</Link>}</section>:preferences.view==='grid'?<div className="media-grid" style={{'--card-min':`${[0,360,310,270,220,185,150,120][preferences.density]}px`} as CSSProperties}>{pageItems.map(item=><article key={item.id} className="media-card"><MediaLink item={item} navigation={source}/></article>)}</div>:<div className="table-scroll"><table className="data-table media-list"><thead className="sr-only"><tr><th>Media</th><th>Tags</th><th>Collection</th><th>Actions</th></tr></thead><tbody>{pageItems.map(item=><tr key={item.id}><td><MediaLink item={item} navigation={source} list/></td><td><div className="tag-list">{item.tags.map(tag=><Link key={tag.id} className="tag" to={libraryURL({...defaultState(),q:tag.name})}>{tag.name}</Link>)}</div></td><td>{item.collectionId!==null&&<Link className="list-collection" to={libraryURL({...defaultState(),collectionId:item.collectionId})}>{collections.data?.find(c=>c.id===item.collectionId)?.name}</Link>}</td><td><div className="list-row-actions"><Button label="Edit media" icon="edit" className="ghost icon-button list-edit" onClick={()=>setEditing([item])}/><label className="list-select-control"><input className="list-select" type="checkbox" aria-label={`Select ${mediaName(item)}`} checked={selected.includes(item.id)} onChange={()=>setSelected(ids=>ids.includes(item.id)?ids.filter(id=>id!==item.id):[...ids,item.id])}/></label></div></td></tr>)}</tbody></table></div>}
  {data&&<ResultPages result={data} onPage={page=>{void search({page});}}/>}
  {editing&&<MetadataEditor items={editing} onClose={()=>setEditing(null)}/>}
 </>;
}
