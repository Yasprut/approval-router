import {availableAccessTypes,initialTestRequest,buildTestRequest} from './form-state.js';
import {compareScenarioExpectation} from './operator-model.js';

// A calculation is tied to an immutable version and input revision. Editing the
// resource cannot silently change a published result or reuse a stale draft.
export function mountResourceConsent(parent,{resource,state,api,send,el,button,field,select,esc,prepare,renderRoute,renderDiagnostics,render}){
 const key=resource.id;state.resourceConsent||={};const view=state.resourceConsent[key]||={source:'published',generation:0};
 const box=el('section','','card resource-consent');box.append(el('h2','Согласование доступа · '+esc(resource.name)));parent.append(box);
 const body=el('div'),feedback=el('div');box.append(body,feedback);
 const attached=()=>box.isConnected&&state.resourceConsent[key]===view;
 const clear=()=>{view.generation++;view.result=null;feedback.replaceChildren();};
 select(box,'Конфигурация для расчёта',view.source,[{id:'published',name:'Опубликованная версия'},{id:'draft',name:'Подготовленный черновик'}],value=>{clear();view.source=value;view.version=null;render();},{draft:false});
 async function load(){const run=++view.generation;view.pending=true;body.replaceChildren(el('p','Читаем выбранную конфигурацию…'));
  try{let version;if(view.source==='published')version=(await api('/admin/active/graph')).active;else version=await prepare();
   if(run!==view.generation||state.resourceConsent[key]!==view)return;if(!version)throw new Error('Опубликованной версии ещё нет.');
   view.version=version;view.request||=initialTestRequest(version.graph);view.request.resource_id=key;
   const types=availableAccessTypes(version.graph,key);if(!types.some(t=>t.id===view.request.access_type_id))view.request.access_type_id=types[0]?.id||'';
   view.examples=await api('/admin/research-scenarios');view.suite=await api('/admin/check-suite');if(run!==view.generation||state.resourceConsent[key]!==view)return;if(attached())draw();else render();
  }catch(e){if(run===view.generation&&attached())body.replaceChildren(el('p',esc(e.message),'order-warning'));}
  finally{if(run===view.generation)view.pending=false;}
 }
 function draw(){body.replaceChildren();const version=view.version;if(!version)return;
  body.append(el('strong',(view.source==='published'?'Опубликованная версия':'Подготовленный черновик')+' · '+esc(version.version_id),'source-label'));
  if(version.source)body.append(el('p',`Черновик ${esc(version.source.draft_id)} · ревизия ${version.source.draft_revision}`,'hint'));
  if(!version.graph.resources?.some(r=>r.id===key&&r.requestable)){body.append(el('p','В этой версии ресурс отсутствует или недоступен для заявки. Для нового ресурса выберите подготовленный черновик.','order-warning'));return;}
  const req=view.request,change=(key,value)=>{clear();req[key]=value;};
  select(body,'Получатель доступа',req.requester_id,version.graph.people||[],v=>change('requester_id',v),{draft:false,sourceGraph:version.graph});
  select(body,'Вид доступа',req.access_type_id,availableAccessTypes(version.graph,key),v=>change('access_type_id',v),{draft:false});
  field(body,'Срок, дней',req.duration_days??'',v=>change('duration_days',v),{draft:false});
  field(body,'Цель заявки',req.purpose||'',v=>change('purpose',v),{draft:false});
  body.append(button('Показать маршрут для заявки',calculate,'action'));
  const examples=el('details','<summary>Сохранённые примеры для этого ресурса</summary>');examples.open=true;
  const items=[...(view.examples?.scenarios||[]).map(x=>({...x,kind:'Дополнительный'})),...(view.suite?.checks||[]).map(x=>({...x,title:x.title||x.id,kind:'Обязательный'}))].filter(x=>x.request?.resource_id===key);
  for(const item of items){const row=el('div','','subcard');row.append(el('strong',esc(item.title)),el('p',`${item.kind} · срок ${esc(item.request.duration_days??'не задан')} · цель ${esc(item.request.purpose||'не задана')}`,'hint'),button('Повторить пример: '+item.title,()=>{clear();view.request={...structuredClone(item.request),duration_days:String(item.request.duration_days??''),purpose:item.request.purpose||''};view.expectation=item.expectation||null;view.virtualIDs=item.virtual_ids||[];draw();calculate();}));examples.append(row);}
  if(!items.length)examples.append(el('p','Сохранённых примеров для этого ресурса пока нет.'));
  let title='',expected='',reason='',note='';field(examples,'Название нового примера',title,v=>title=v,{draft:false});select(examples,'Ожидаемый результат примера',expected,[{id:'ready',name:'Маршрут должен быть готов'},{id:'unresolved',name:'Маршрут не должен быть построен'}],v=>expected=v,{empty:true,draft:false});field(examples,'Ожидаемый код причины (для неготового маршрута)',reason,v=>reason=v,{draft:false});field(examples,'Почему ожидается такой результат',note,v=>note=v,{draft:false});
  examples.append(button('Сохранить заявку как пример',async()=>{try{const built=buildTestRequest(view.request,version.graph);if(!built.request)throw new Error(Object.values(built.errors).join(' '));if(!title.trim())throw new Error('Задайте название примера.');if(!expected||!note.trim()||expected==='unresolved'&&!reason.trim())throw new Error('Задайте независимое ожидание и его объяснение.');
   const set=await api('/admin/research-scenarios');
   const sample={id:'resource-case-'+crypto.randomUUID(),title:title.trim(),request:{...built.request,duration_days:String(built.request.duration_days??''),purpose:built.request.purpose||''},virtual_ids:view.virtualIDs||[],source:version.version_id,expectation:{state:expected,reason_code:expected==='unresolved'?reason.trim():'',note:note.trim(),check_tasks:false,tasks:[]}};
   view.examples=await send('/admin/research-scenarios','PUT',{expected_revision:set.revision,scenarios:[...set.scenarios,sample]});draw();
  }catch(e){feedback.replaceChildren(el('p',esc(e.message),'order-warning'));}}));body.append(examples);
  if(view.result)show();
 }
 function show(){feedback.replaceChildren();feedback.append(el('p',(view.source==='published'?'Опубликованная версия':'Подготовленный черновик')+' · '+esc(view.version.version_id),'source-label'));renderRoute(feedback,view.result.result,view.version.graph,'Маршрут выбранной заявки');renderDiagnostics(feedback,view.result.diagnostics,view.version.graph);if(view.expectation)feedback.append(el('p',esc(compareScenarioExpectation(view.expectation,view.result.result).text)));}
 async function calculate(){if(view.calculating)return;clear();const run=view.generation,version=view.version,built=buildTestRequest(view.request,version.graph);
  if(!built.request){feedback.append(el('p',esc(Object.values(built.errors).join(' ')),'order-warning'));return;}
  view.calculating=true;feedback.append(el('p','Рассчитываем маршрут…'));
  try{if(view.source==='draft'){const draft=await api('/admin/drafts/'+encodeURIComponent(version.source.draft_id));if(state.dirty||draft.revision!==version.source.draft_revision)throw new Error('Черновик изменился. Обновите источник расчёта.');}
   const result=await send('/admin/versions/'+encodeURIComponent(version.version_id)+'/calculate','POST',{...built.request,virtual_absent_user_ids:view.virtualIDs||[]});if(run!==view.generation||!attached())return;view.result=result;show();
  }catch(e){if(run===view.generation&&attached())feedback.replaceChildren(el('p',esc(e.message),'order-warning'));}finally{view.calculating=false;}
 }
 box.append(button('Обновить выбранную конфигурацию',()=>{clear();load();}));
 queueMicrotask(()=>{if(!attached())return;if(view.version)draw();else if(!view.pending)load();else body.replaceChildren(el('p','Подготовка выбранной конфигурации…'));});
}
