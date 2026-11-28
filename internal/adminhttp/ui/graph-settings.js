import {EDGE_TYPES,validPosition,clampScale} from './graph-model.js';

const sessions = new Map();
const storageKey = context=>`router.graph-view.v1:${context}`;
export function graphSettings(context,model) {
  if (sessions.has(context)) return sessions.get(context);
  let saved={};
  try {saved=JSON.parse(localStorage.getItem(storageKey(context))||'{}')||{};} catch { /* A bad/disabled storage must not hide the graph. */ }
  const settings={layoutVersion:2,positions:{},localViews:{},cameras:{},scope:'',focusKey:'',focusDepth:1,collapsed:[],showBoundary:true,selected:null,
    layers:{parent:true,uses:true,assignments:true,memberships:false,replacements:false},undo:[]};
  for (const [key,position] of Object.entries(saved.positions||{})) if (model.byKey.has(key)&&validPosition(position)) settings.positions[key]={x:position.x,y:position.y};
  for (const [key,camera] of Object.entries(saved.cameras||{})) if (camera&&Number.isFinite(camera.x)&&Number.isFinite(camera.y)&&Number.isFinite(camera.scale)&&camera.scale>0) {
    if(key!=='catalog'&&saved.layoutVersion!==2)continue;
    settings.cameras[key]={x:camera.x,y:camera.y,scale:clampScale(camera.scale),mode:camera.mode==='fit'?'fit':'manual',viewportWidth:Number.isFinite(camera.viewportWidth)?camera.viewportWidth:undefined,viewportHeight:Number.isFinite(camera.viewportHeight)?camera.viewportHeight:undefined};
  }
  settings.scope=model.graph.resources?.some(resource=>resource.id===saved.scope)?saved.scope:'';
  settings.collapsed=Array.isArray(saved.collapsed)?saved.collapsed.filter(id=>model.graph.resources?.some(resource=>resource.id===id)):[];
  settings.showBoundary=saved.showBoundary!==false;
  for (const type of Object.keys(EDGE_TYPES)) if (typeof saved.layers?.[type]==='boolean') settings.layers[type]=saved.layers[type];
  if(model.byKey.has(saved.focusKey))settings.focusKey=saved.focusKey;
  if([0,1,2].includes(saved.focusDepth))settings.focusDepth=saved.focusDepth;
  for(const [key,view] of Object.entries(saved.localViews||{})) {
    if(!view||typeof view!=='object')continue;
    const local={positions:{},layers:{...settings.layers},hidden:[],undo:[]};
    for(const [node,position] of Object.entries(view.positions||{}))if(model.byKey.has(node)&&validPosition(position))local.positions[node]={x:position.x,y:position.y};
    for(const type of Object.keys(EDGE_TYPES))if(typeof view.layers?.[type]==='boolean')local.layers[type]=view.layers[type];
    if(Array.isArray(view.hidden))local.hidden=view.hidden.filter(node=>model.byKey.has(node));
    settings.localViews[key]=local;
  }
  if (saved.selected&&((saved.selected.kind==='node'&&model.byKey.has(saved.selected.key))||(saved.selected.kind==='edge'&&model.edges.some(edge=>edge.key===saved.selected.key)))) settings.selected=saved.selected;
  sessions.set(context,settings);
  return settings;
}
export function saveGraphSettings(context,settings) {
  const {undo,...persisted}=settings;
  persisted.localViews=Object.fromEntries(Object.entries(settings.localViews).map(([key,{undo,...view}])=>[key,view]));
  try {localStorage.setItem(storageKey(context),JSON.stringify(persisted));return true;} catch {return false;}
}
