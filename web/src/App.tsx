import {useEffect,useRef,useState} from 'react';
import {NavLink,Outlet,ScrollRestoration,useRouteError,useLocation,Link,matchPath,type Location} from 'react-router';
import {Button} from './components/Button';
import {Icon} from './components/Icon';
import {readPreferences,savePreferences,type Preferences} from './preferences';
import {isHistoryOrigin,positiveID,safeOrigin} from './catalog/url';
import {resultsKey} from './viewer/return';
import {errorMessage} from './api/client';
import {useUploads} from './uploads/runtime';
import {pendingUploadCount} from './uploads/stages';

export interface AppContext {preferences:Preferences;setPreferences:(p:Preferences)=>void}

function useResultFocus(location: Location) {
 const previous = useRef<Location | null>(null);
 useEffect(() => {
  const from = previous.current;
  previous.current = location;
  // Back reuses the original results entry. Restore the link from the entry we left.
  const returning = from && resultsKey(from.state) === location.key;
  const collectionId = returning && matchPath('/library', from.pathname)
   ? positiveID(new URLSearchParams(from.search).get('collectionId')) : undefined;
  const id = returning
   ? collectionId ?? positiveID(matchPath('/content/:id', from.pathname)?.params.id)
   : location.state?.restoreItemFocus;
  if (!Number.isSafeInteger(id)) return;
  const type = collectionId === undefined ? 'item' : 'collection';
  const link = document.querySelector<HTMLAnchorElement>(`a[data-${type}-id="${id}"]`);
  (link ?? document.getElementById('workspace'))?.focus({ preventScroll: true });
 }, [location]);
}

export function App(){
 const location=useLocation();
 useResultFocus(location);
 const {pathname,search}=location;
 const origin=safeOrigin(new URLSearchParams(search).get('origin'));
 const viewerSection=isHistoryOrigin(origin)?'/history':'/library';
 const activeSection=pathname.startsWith('/content/')?viewerSection:pathname.replace(/\/$/,'');
 const uploadCount=pendingUploadCount(useUploads());
 const [preferences,setPreferences]=useState(readPreferences);
 useEffect(()=>{savePreferences(preferences);document.documentElement.classList.toggle('sidebar-collapsed',!preferences.sidebarOpen);},[preferences]);
 const links=[['/library','Library','library'],['/history','History','history'],['/collections','Collections','folder'],['/tags','Tags','tag'],['/categories','Categories','bookmark']] as const;
 return <><a className="skip-link" href="#workspace">Skip to content</a><Button icon="menu" className="ghost icon-button sidebar-toggle" label={preferences.sidebarOpen?'Collapse sidebar':'Expand sidebar'} aria-controls="sidebar" aria-expanded={preferences.sidebarOpen} onClick={()=>setPreferences({...preferences,sidebarOpen:!preferences.sidebarOpen})}/><div className="app-shell"><aside id="sidebar" className="sidebar" aria-label="Main navigation"><Link className="nav-brand" to="/library" aria-label="TagFiles">TagFiles</Link><nav className="nav-section nav-primary" aria-label="Library navigation">{links.map(([to,label,icon])=><Link key={to} to={to} aria-current={activeSection===to?'page':undefined} className={`nav-link${activeSection===to?' active':''}`} aria-label={label} title={label}><Icon name={icon}/><span className="nav-label">{label}</span></Link>)}</nav><div className="nav-section nav-bottom"><NavLink to="/uploads" className={({isActive})=>`nav-link${isActive?' active':''}`} aria-label="Uploads" title="Uploads"><Icon name="upload"/><span className="nav-label">Uploads</span>{uploadCount>0&&<span className="nav-count" aria-label={`${uploadCount} pending uploads`}>{uploadCount}</span>}</NavLink></div></aside><main id="workspace" className="workspace" tabIndex={-1}><Outlet context={{preferences,setPreferences} satisfies AppContext}/></main></div><ScrollRestoration/></>;
}
export function RouteError(){
 const error=useRouteError();
 const location=useLocation();
 const origin=safeOrigin(new URLSearchParams(location.search).get('origin'));
 const fromHistory=location.pathname.startsWith('/content/') && isHistoryOrigin(origin);
 return <section className="empty-state"><h1>Unable to open this page</h1>
   <p role="alert">{errorMessage(error)}</p>
   <Link className="button secondary" to={fromHistory?origin:'/library'}>{fromHistory?'Back to History':'Back to library'}</Link>
 </section>;
}
