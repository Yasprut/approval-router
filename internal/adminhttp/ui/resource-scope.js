import {descendants,resourcePath} from './graph-model.js';

// Catalog-only scope preview. Working and potential policy decisions remain in
// Rego; attributes, request fields and approvals are not evaluated here.
export function scopeFacts(graph,scope){
 return {boundary:descendants(graph,scope.root_id),selected:new Set(scope.selected_resource_ids||[]),excluded:new Set(scope.excluded_resource_ids||[]),branches:new Set((scope.excluded_subtree_ids||[]).flatMap(id=>[...descendants(graph,id)]))};
}
export function scopeReason(graph,scope,resourceID,facts){
 if(!scope)return '';
 facts||=scopeFacts(graph,scope);
 if(!facts.boundary.has(resourceID))return 'outside_root';
 if(resourceID===scope.root_id)return scope.include_root?'':'root_excluded';
 if(scope.mode==='selected')return facts.selected.has(resourceID)?'':'not_selected';
 if(facts.excluded.has(resourceID))return 'resource_excluded';
 if(facts.branches.has(resourceID))return 'branch_excluded';
 return '';
}
export const scopeReasonLabels={outside_root:'Ресурс вне общего корня',root_excluded:'Сам корневой узел не включён',not_selected:'Ресурс не выбран',resource_excluded:'Ресурс явно исключён',branch_excluded:'Ресурс находится в исключённой ветви'};
export function scopeMembers(graph,scope){const facts=scope?scopeFacts(graph,scope):null;return (graph.resources||[]).filter(r=>!scopeReason(graph,scope,r.id,facts));}
export function scopeIssues(graph,scope){
 if(!scope)return {};
 const issues={},boundary=descendants(graph,scope.root_id);
 if(!boundary.size)issues['scope:root']='Выберите существующий общий корень.';
 if(!['subtree','selected'].includes(scope.mode))issues['scope:mode']='Выберите режим области.';
 for(const key of ['selected_resource_ids','excluded_resource_ids','excluded_subtree_ids']){
  const values=scope[key]||[];
  if(!Array.isArray(values)||new Set(values).size!==values.length)issues['scope:'+key]='В списке области должны быть разные ресурсы.';
  else if(values.some(id=>!boundary.has(id)||id===scope.root_id))issues['scope:'+key]='В списке остались ресурсы вне общего корня или сам корень. Исправьте список; прежний выбор сохранён.';
 }
 if(scope.mode==='subtree'&&scope.selected_resource_ids?.length)issues['scope:selected']='Для всей ветви не нужен фиксированный список.';
 if(scope.mode==='selected'&&(scope.excluded_resource_ids?.length||scope.excluded_subtree_ids?.length))issues['scope:exclusions']='Для фиксированного списка снимите выбор ненужных ресурсов.';
 return issues;
}
export function scopeSummary(graph,scope){
 if(!scope)return 'Область задаётся условиями';
 const resource=graph.resources?.find(r=>r.id===scope.root_id);
 const root=resource&&(graph.resources||[]).filter(r=>r.name===resource.name).length===1?resource.name:resourcePath(graph,scope.root_id)||scope.root_id||'корень не выбран';
 return `${scope.mode==='subtree'?'Вся ветвь':'Выбранные ресурсы'}: ${root} · ${scope.include_root?'с корнем':'без корня'} · ${scopeMembers(graph,scope).length} ресурсов`;
}
export function selectScopeDescendants(graph,scope,nodeID){
 const boundary=descendants(graph,scope.root_id),selected=new Set(scope.selected_resource_ids||[]);
 for(const id of descendants(graph,nodeID))if(id!==nodeID&&id!==scope.root_id&&boundary.has(id))selected.add(id);
 scope.selected_resource_ids=[...selected];
}

export function mountResourceScope(parent,policy,{graph,el,button,select,check,render,markDirty,state}){
 const g=graph(),box=el('section','','rule-section resource-scope');box.append(el('h3','Где действует политика'));
 const scope=policy.resource_scope;
 select(box,'Режим области',scope?.mode||'conditions',[
  {id:'conditions',name:'По условиям (как раньше)'},{id:'subtree',name:'Вся ветвь, кроме исключений'},{id:'selected',name:'Только выбранные ресурсы'}
 ],mode=>{
  if(mode==='conditions')delete policy.resource_scope;
  else{
   const prior=policy.resource_scope;
   policy.resource_scope={root_id:prior?.root_id||'',mode,include_root:prior?.include_root||false};
   if(mode==='selected')policy.resource_scope.selected_resource_ids=prior?scopeMembers(g,prior).filter(r=>r.id!==prior.root_id).map(r=>r.id):[];
   graph().policy_semantics_version=Math.max(3,graph().policy_semantics_version||1);
  }
  render();
 });
 box.append(el('p','Область и все условия работают вместе. Исключение отключает только эту политику. Согласующие и атрибуты берутся с целевого ресурса.','hint'));
 parent.append(box);if(!scope)return;
 select(box,'Общий корень',scope.root_id,g.resources||[],value=>{scope.root_id=value;render();});
 check(box,'Также применять к самому корню',scope.include_root,value=>{scope.include_root=value;render();});
 const summary=el('p');summary.textContent=scopeSummary(g,scope);summary.className='scope-summary';summary.setAttribute('role','status');box.append(summary);
 box.append(el('p',scope.mode==='subtree'?'Новые потомки войдут в область после публикации изменений каталога. Переносы меняют охват. Исключённая ветвь включает её будущих потомков.':'Список фиксирован: новые ресурсы сами не добавляются. Все выбранные ресурсы должны оставаться внутри общего корня.','hint'));
 const update=(key,id,yes)=>{const ids=new Set(scope[key]||[]);yes?ids.add(id):ids.delete(id);scope[key]=[...ids];render();};
 if(scope.mode==='selected'){
  const actions=el('div','','row');
  const all=button('Выбрать всех потомков',()=>{selectScopeDescendants(g,scope,scope.root_id);markDirty();render();});all.disabled=!scope.root_id;
  actions.append(all,button('Снять выбор потомков',()=>{scope.selected_resource_ids=[];markDirty();render();}));box.append(actions);
 }
 const boundary=descendants(g,scope.root_id);
 for(const [key,label] of [['selected_resource_ids','Выбранные ресурсы'],['excluded_resource_ids','Исключённые ресурсы'],['excluded_subtree_ids','Исключённые ветви']]){
  const values=scope[key]||[];
  if(!values.length)continue;
  const list=el('details');const caption=el('summary');caption.textContent=`${label}: ${values.length}`;list.append(caption);
  for(const id of values){const row=el('div','','row');const text=el('span');text.textContent=(resourcePath(g,id)||id)+(!boundary.has(id)?' · вне общего корня':id===scope.root_id?' · корень включается отдельно':'');row.append(text,button('Убрать из списка',()=>{update(key,id,false);markDirty();}));list.append(row);}box.append(list);
 }
 for(const problem of Object.values(scopeIssues(g,scope))){const warning=el('p');warning.textContent=problem;warning.className='field-error';box.append(warning);}
 if(!boundary.size)return;
 // Search and tree selection use the loaded graph and make no HTTP requests.
 const key=policy.id,search=document.createElement('input');search.type='search';search.setAttribute('aria-label','Поиск в области');search.placeholder='Поиск по имени или пути';search.value=state.scopeSearch?.[key]||'';
 const list=el('div','','scope-tree');box.append(search,list);
 const treeCheck=(row,label,caption,value,change)=>{
  const input=check(row,label,value,change);input.setAttribute('aria-label',label);
  // Keep the full path for accessibility while displaying it only once per row.
  input.parentElement.lastChild.textContent=caption;
 };
 const fill=()=>{
  list.replaceChildren();const query=search.value.trim().toLocaleLowerCase('ru'),facts=scopeFacts(g,scope);
  const rows=(g.resources||[]).filter(r=>boundary.has(r.id)&&r.id!==scope.root_id).map(r=>({r,path:resourcePath(g,r.id)})).sort((a,b)=>a.path.localeCompare(b.path,'ru'));
  for(const {r,path} of rows){
   if(query&&!`${path} ${r.id}`.toLocaleLowerCase('ru').includes(query))continue;
   const row=el('div','','scope-tree-row');const title=el('strong');title.textContent=path.replace(resourcePath(g,scope.root_id)+' → ','');title.title=path;row.append(title);
   if(scope.mode==='selected'){
    treeCheck(row,'Выбрать: '+path,'Выбрать ресурс',scope.selected_resource_ids?.includes(r.id),yes=>update('selected_resource_ids',r.id,yes));
    if((g.resources||[]).some(child=>child.parent_id===r.id))row.append(button('Выбрать потомков: '+r.name,()=>{selectScopeDescendants(g,scope,r.id);markDirty();render();}));
   }else{
    treeCheck(row,'Исключить ресурс: '+path,'Исключить только этот узел',scope.excluded_resource_ids?.includes(r.id),yes=>update('excluded_resource_ids',r.id,yes));
    treeCheck(row,'Исключить ветвь: '+path,'Исключить узел и потомков',scope.excluded_subtree_ids?.includes(r.id),yes=>update('excluded_subtree_ids',r.id,yes));
    const reason=scopeReason(g,scope,r.id,facts);if(reason){const status=el('small');status.textContent=scopeReasonLabels[reason];row.append(status);}
   }
   list.append(row);
  }
  if(!list.childElementCount){const text=el('p');text.textContent=query?'По поиску ничего не найдено.':'У выбранного корня пока нет потомков.';list.append(text);}
 };search.oninput=()=>{state.scopeSearch||={};state.scopeSearch[key]=search.value;fill();};fill();
}
