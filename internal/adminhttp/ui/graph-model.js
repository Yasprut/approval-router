// Presentation model only: none of these functions expands a request/policy
// scope or changes catalog relationships. Typed keys keep equal UIDs distinct.
export const NODE_WIDTH = 250;
export const NODE_HEIGHT = 84;
export const EDGE_TYPES = {
  parent:{label:'Структура',color:'#526879',dash:''},
  uses:{label:'Использование',color:'#2469ab',dash:'9 4'},
  assignments:{label:'Назначения',color:'#13735b',dash:''},
  memberships:{label:'Членство',color:'#936010',dash:'3 4'},
  replacements:{label:'Замены',color:'#81479a',dash:'10 3 2 3'}
};
export const NODE_TYPES = {resource:'Ресурс',group:'Группа',person:'Человек'};
export const nodeKey = (type,id)=>`${type}:${id}`;
const ordered = items=>[...(items||[])].sort((a,b)=>a.id<b.id?-1:a.id>b.id?1:0);
export function graphModel(graph) {
  const nodes = ['resource','group','person'].flatMap(type=>ordered(graph[{resource:'resources',group:'groups',person:'people'}[type]])
    .map(record=>({key:nodeKey(type,record.id),type,record})));
  const byKey = new Map(nodes.map(node=>[node.key,node]));
  const edges = [];
  const named = (collection,id)=>(graph[collection]||[]).find(record=>record.id===id)?.name||id;
  const add = (type,id,from,to,label,record)=>{
    if (byKey.has(from)&&byKey.has(to)) edges.push({key:`${type}:${id}`,type,id,from,to,label,record});
  };
  for (const resource of ordered(graph.resources)) if (resource.parent_id) {
    add('parent',resource.id,nodeKey('resource',resource.parent_id),nodeKey('resource',resource.id),'Структурный родитель → потомок',resource);
  }
  for (const use of ordered(graph.uses)) add('uses',use.id,nodeKey('resource',use.consumer_id),nodeKey('resource',use.provider_id),`Использует · порядок ${use.order||'не задан'}`,use);
  for (const assignment of ordered(graph.assignments)) add('assignments',assignment.id,nodeKey(assignment.subject_kind,assignment.subject_id),nodeKey('resource',assignment.resource_id),`Назначение: ${named('roles',assignment.role_id)}`,assignment);
  for (const member of ordered(graph.memberships)) add('memberships',member.id,nodeKey('person',member.person_id),nodeKey('group',member.group_id),'Участник группы',member);
  const replacements = {delegate:'Персональный заместитель',manager:'Руководитель',peer:'Сопоставимая роль'};
  for (const replacement of ordered(graph.replacements)) add('replacements',replacement.id,nodeKey('person',replacement.person_id),nodeKey('person',replacement.replacement_person_id),replacements[replacement.kind]||replacement.kind,replacement);
  return {nodes,edges,byKey,graph};
}
export function resourceTree(graph) {
  const resources = ordered(graph.resources);
  const byID = new Map(resources.map(resource=>[resource.id,resource]));
  const children = new Map(resources.map(resource=>[resource.id,[]]));
  const roots = [];
  for (const resource of resources) {
    if (byID.has(resource.parent_id)) children.get(resource.parent_id).push(resource);
    else roots.push(resource);
  }
  return {resources,byID,children,roots};
}
export function descendants(graph,resourceID) {
  const tree = resourceTree(graph), found = new Set();
  const visit = id=>{
    if (found.has(id)||!tree.byID.has(id)) return;
    found.add(id);
    for (const child of tree.children.get(id)) visit(child.id);
  };
  visit(resourceID);
  return found;
}
export function resourcePath(graph,resourceID) {
  const tree = resourceTree(graph), parts = [], seen = new Set();
  let resource = tree.byID.get(resourceID);
  while (resource&&!seen.has(resource.id)) {
    seen.add(resource.id);parts.unshift(resource.name);resource=tree.byID.get(resource.parent_id);
  }
  return parts.join(' → ');
}
export function graphView(model,scope='',showBoundary=true,layers={}) {
  if (!scope) return {nodes:model.nodes,edges:model.edges.filter(edge=>layers[edge.type]!==false),boundary:new Set(),boundaryCount:0};
  const resourceIDs = descendants(model.graph,scope);
  const core = new Set([...resourceIDs].map(id=>nodeKey('resource',id)));
  for (const edge of model.edges) if (edge.type==='assignments'&&core.has(edge.to)) core.add(edge.from);
  for (const edge of model.edges) if (edge.type==='memberships'&&core.has(edge.to)) core.add(edge.from);
  // External context is one hop, never a traversal of uses or another tree.
  const boundary = new Set();
  for (const edge of model.edges) {
    if (core.has(edge.from)&&!core.has(edge.to)) boundary.add(edge.to);
    if (core.has(edge.to)&&!core.has(edge.from)) boundary.add(edge.from);
  }
  const visible = new Set([...core,...(showBoundary?boundary:[])]);
  const edges = model.edges.filter(edge=>layers[edge.type]!==false&&visible.has(edge.from)&&visible.has(edge.to)
    &&(core.has(edge.from)||core.has(edge.to)));
  return {nodes:model.nodes.filter(node=>visible.has(node.key)),edges,boundary,boundaryCount:boundary.size};
}
// Traverse only the enabled relationship layers. Hidden objects also stop the
// traversal, so hiding a team does not leave its members scattered around it.
export function focusedView(model,key,depth=1,layers={},hidden=[]) {
  const excluded=new Set(hidden.filter(item=>item!==key));
  const edges=model.edges.filter(edge=>layers[edge.type]!==false&&!excluded.has(edge.from)&&!excluded.has(edge.to));
  const visible=new Set(model.byKey.has(key)?[key]:[]);
  let frontier=new Set(visible);
  for(let step=0;step<depth;step++) {
    const next=new Set();
    for(const edge of edges) {
      if(frontier.has(edge.from)&&!visible.has(edge.to))next.add(edge.to);
      if(frontier.has(edge.to)&&!visible.has(edge.from))next.add(edge.from);
    }
    for(const neighbor of next)visible.add(neighbor);
    frontier=next;
  }
  return {nodes:model.nodes.filter(node=>visible.has(node.key)),edges:edges.filter(edge=>visible.has(edge.from)&&visible.has(edge.to)),boundary:new Set(),boundaryCount:0};
}
export function withoutHiddenNodes(view,hidden=[]) {
  const excluded=new Set(hidden),visible=new Set(view.nodes.filter(node=>!excluded.has(node.key)).map(node=>node.key));
  return {...view,nodes:view.nodes.filter(node=>visible.has(node.key)),edges:view.edges.filter(edge=>visible.has(edge.from)&&visible.has(edge.to))};
}
export function compactLayout(model,view) {
  const visible=new Set(view.nodes.map(node=>node.key));
  // Derive geometry from the visible subset, never from the full catalog's
  // coordinates. The original records and structural parents remain intact.
  return autoLayout({...model,nodes:view.nodes,edges:view.edges,
    graph:{...model.graph,resources:model.graph.resources?.filter(resource=>visible.has(nodeKey('resource',resource.id)))}});
}
export function autoLayout(model) {
  const tree = resourceTree(model.graph), positions = {}, seen = new Set();
  let row = 0, maxDepth = 0;
  function place(resource,depth) {
    if (seen.has(resource.id)) return null;
    seen.add(resource.id);maxDepth=Math.max(maxDepth,depth);
    const childRows = (tree.children.get(resource.id)||[]).map(child=>place(child,depth+1)).filter(value=>value!==null);
    const y = childRows.length?(childRows[0]+childRows.at(-1))/2:row++*120+40;
    positions[nodeKey('resource',resource.id)]={x:40+depth*330,y};
    return y;
  }
  for (const root of tree.roots) {place(root,0);row+=0.3;}
  // Unsaved invalid cycles must still be visible instead of disappearing.
  for (const resource of tree.resources) if (!seen.has(resource.id)) {place(resource,0);row+=0.3;}
  function placeColumn(type,x) {
    const nodes = model.nodes.filter(node=>node.type===type).map(node=>{
      const targets = model.edges.filter(edge=>edge.from===node.key&&positions[edge.to]).map(edge=>positions[edge.to].y);
      return {node,desired:targets.length?targets.reduce((a,b)=>a+b,0)/targets.length:Infinity};
    }).sort((a,b)=>a.desired-b.desired||(a.node.key<b.node.key?-1:1));
    let previous = -120;
    for (const {node,desired} of nodes) {
      const y=Math.max(Number.isFinite(desired)?desired:previous+120,previous+120);
      positions[node.key]={x,y};previous=y;
    }
  }
  placeColumn('group',40+(maxDepth+1)*330);
  placeColumn('person',40+(maxDepth+2)*330);
  return positions;
}
export function nodeBounds(nodes,positions) {
  if (!nodes.length) return {x:0,y:0,width:NODE_WIDTH,height:NODE_HEIGHT};
  const points=nodes.map(node=>positions[node.key]).filter(Boolean);
  const x=Math.min(...points.map(p=>p.x)),y=Math.min(...points.map(p=>p.y));
  return {x,y,width:Math.max(...points.map(p=>p.x+NODE_WIDTH))-x,height:Math.max(...points.map(p=>p.y+NODE_HEIGHT))-y};
}
export const clampScale = scale=>Math.max(0.0001,Math.min(3,scale));
export function fittedCamera(bounds,width,height) {
  const scale=clampScale(Math.min(1,(Math.max(width,100)-64)/bounds.width,(Math.max(height,100)-64)/bounds.height));
  return {x:width/2-(bounds.x+bounds.width/2)*scale,y:height/2-(bounds.y+bounds.height/2)*scale,scale,mode:'fit'};
}
export function zoomCamera(camera,factor,anchor) {
  const scale=clampScale(camera.scale*factor),ratio=scale/camera.scale;
  return {x:anchor.x-(anchor.x-camera.x)*ratio,y:anchor.y-(anchor.y-camera.y)*ratio,scale,mode:'manual'};
}
export function edgeGeometry(edge,positions,index=0) {
  const a=positions[edge.from],b=positions[edge.to];
  if (!a||!b) return {path:'',label:{x:0,y:0}};
  const offset=(index%5-2)*9;
  if (Math.abs(a.x-b.x)<NODE_WIDTH) {
    const x=Math.max(a.x,b.x)+NODE_WIDTH+32+(index%4)*16;
    const start={x:a.x+NODE_WIDTH,y:a.y+NODE_HEIGHT/2+offset};
    const end={x:b.x+NODE_WIDTH+5,y:b.y+NODE_HEIGHT/2-offset};
    if (edge.from===edge.to) return {path:`M ${start.x} ${start.y} C ${x+40} ${start.y-100}, ${x+40} ${start.y+100}, ${end.x} ${end.y+22}`,label:{x:x+10,y:start.y-48}};
    return {path:`M ${start.x} ${start.y} C ${x} ${start.y}, ${x} ${end.y}, ${end.x} ${end.y}`,label:{x:x+4,y:(start.y+end.y)/2-8}};
  }
  const forward=b.x>a.x;
  const start={x:a.x+(forward?NODE_WIDTH:0),y:a.y+NODE_HEIGHT/2+offset};
  const end={x:b.x+(forward?-5:NODE_WIDTH+5),y:b.y+NODE_HEIGHT/2-offset};
  const middle=(start.x+end.x)/2;
  return {path:`M ${start.x} ${start.y} C ${middle} ${start.y}, ${middle} ${end.y}, ${end.x} ${end.y}`,label:{x:middle,y:(start.y+end.y)/2-9}};
}
export function validPosition(position) {
  return position&&Number.isFinite(position.x)&&Number.isFinite(position.y)&&Math.abs(position.x)<=100000&&Math.abs(position.y)<=100000;
}
export function validateRelation(graph,type,values,editingID='') {
  const exists=(collection,id)=>(graph[collection]||[]).some(record=>record.id===id);
  if (type==='parent') {
    if (!exists('resources',values.resource_id)) return 'Выберите дочерний ресурс.';
    if (values.parent_id&&!exists('resources',values.parent_id)) return 'Выберите структурного родителя.';
    if (descendants(graph,values.resource_id).has(values.parent_id)) return 'Родитель не может быть самим ресурсом или его потомком: получится цикл.';
    return '';
  }
  const fields={uses:{consumer_id:'resources',provider_id:'resources'},assignments:{resource_id:'resources',role_id:'roles',subject_id:values.subject_kind==='group'?'groups':'people'},memberships:{person_id:'people',group_id:'groups'},replacements:{person_id:'people',replacement_person_id:'people'}}[type];
  if (!fields) return 'Выберите тип связи.';
  for (const [field,collection] of Object.entries(fields)) if (!exists(collection,values[field])) return 'Выберите все стороны связи из каталога.';
  if (type==='uses'&&values.consumer_id===values.provider_id) return 'Ресурс не может использовать сам себя.';
  if (type==='uses'&&(!Number.isSafeInteger(values.order??0)||(values.order??0)<0)) return 'Введите целое неотрицательное число для порядка. 0 означает «не задан».';
  if (type==='replacements'&&values.person_id===values.replacement_person_id) return 'Человек не может заменять сам себя.';
  if (type==='assignments'&&!['person','group'].includes(values.subject_kind)) return 'Выберите человека или группу.';
  if (type==='replacements'&&!['delegate','manager','peer'].includes(values.kind)) return 'Выберите вид замены.';
  const duplicate=(graph[type]||[]).some(record=>record.id!==editingID&&Object.keys(fields).every(field=>record[field]===values[field])
    &&(type!=='assignments'||record.subject_kind===values.subject_kind)&&(type!=='replacements'||record.kind===values.kind));
  return duplicate?'Такая связь уже существует. Выберите её для изменения.':'';
}
