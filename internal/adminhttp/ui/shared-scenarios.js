import {buildTestRequest,availableAccessTypes} from './form-state.js';
import {scenarioCompatibility,compareScenarioExpectation} from './operator-model.js';
import {validateScenarioFile} from './research-model.js';
import {validateExpectation} from './scenario-format.js';
const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n;};
const scenarioID=()=> 'scenario-'+crypto.randomUUID();
export function validateSharedScenario(item){
 if(!item.id||!item.title?.trim()||item.title.length>200||!item.request?.requester_id||!item.request.resource_id||!item.request.access_type_id)throw new Error('Задайте название и параметры заявки.');
 validateExpectation(item.expectation);return item;
}
export function requestDescription(request,g){
 const resource=g.resources?.find(r=>r.id===request.resource_id),category=g.categories?.find(c=>c.id===resource?.category_id);
 return `${resource?.name||request.resource_id} · ${category?.access_types?.find(a=>a.id===request.access_type_id)?.name||request.access_type_id} · ${request.duration_days?request.duration_days+' дней':'срок не задан'} · ${request.purpose?'цель: '+request.purpose:'цель не задана'} · получатель: ${g.people?.find(p=>p.id===request.requester_id)?.name||request.requester_id}`;
}
export function expectedTaskLabel(t,g){
 const policy=g.policies?.find(p=>p.tasks?.some(v=>v.id===t.task_id)),task=policy?.tasks.find(v=>v.id===t.task_id),role=g.roles?.find(r=>r.id===task?.role_id)?.name||t.task_id;
 return `Этап ${t.stage} · ${policy?.name||t.task_id} → ${role} · ${g.resources?.find(r=>r.id===t.resource_id)?.name||t.resource_id} · ${t.mode==='all'?'нужны все':'достаточно одного'}: ${t.candidate_ids.map(id=>g.people?.find(p=>p.id===id)?.name||id).join(', ')}`;
}
export function mountSharedScenarios(parent,{state,api,send,render,message,changeTestRequest,renderRoute}){
 const prepared=state.prepared,g=prepared.graph;
 const scopeKey=(state.session?.user?.id||'trusted')+':'+(state.authority?.revision||0);
 if(state.examplesScope!==scopeKey){state.sharedScenarios=null;state.examplesScope=scopeKey;}
 const key='router-research-v1:'+encodeURIComponent(prepared.source?.draft_id||state.draft?.id||'standalone');
 const section=node('section','','card check-examples shared-scenarios');section.append(node('h2','Проверочные примеры'),node('p','Личный пример хранится в этом браузере; пример команды — на сервере и виден коллегам в разрешённых областях. Оба помогают проверке, но не блокируют публикацию и не меняют обязательный набор.','hint'));parent.append(section);
 const status=node('p');status.setAttribute('role','status');section.append(status);
 const action=(label,fn)=>{const b=node('button',label,'action secondary');b.type='button';b.onclick=fn;return b;};
 const currentRequest=()=>({...structuredClone(state.testRequest),purpose:state.testRequest.purpose||'',duration_days:String(state.testRequest.duration_days??'')});
 const fresh=()=>({id:'',storage:'personal',title:'',request:currentRequest(),virtual_ids:[...(state.testVirtualIDs||[])],state:'ready',reason_code:'',note:'',check_tasks:false,tasks:[],base_revision:state.sharedScenarios?.revision??null});
 state.exampleDraft||=fresh();const form=state.exampleDraft;
 let personal=[];try{const saved=localStorage.getItem(key);if(saved)personal=validateScenarioFile(JSON.parse(saved)).map((item,index)=>({...item,id:item.id||'legacy-'+index}));}catch(e){status.textContent='Личные примеры не прочитаны: '+e.message;}
 const results=state.exampleResults||={};
 const list=node('div','','example-list');
 function persist(items){localStorage.setItem(key,JSON.stringify({format_version:1,scenarios:validateScenarioFile({format_version:1,scenarios:items})}));personal=items;}
 async function load(){try{state.sharedScenarios=await api('/admin/research-scenarios?refresh='+Date.now());if(form.base_revision===null)form.base_revision=state.sharedScenarios.revision;if(section.isConnected)drawList();}catch(e){status.textContent='Примеры команды не прочитаны: '+e.message;}}
 section.append(action('Обновить примеры команды',load));
 function field(parent,label,value,change){const wrap=node('label',label,'field'),input=node('input');input.value=value??'';input.setAttribute('aria-label',label);input.oninput=()=>change(input.value);wrap.append(input);parent.append(wrap);return input;}
 function choice(parent,label,value,items,change){const wrap=node('label',label,'field'),select=node('select');select.setAttribute('aria-label',label);select.add(new Option('— выберите —',''));for(const item of items)select.add(new Option(item.name,item.id));if(value&&!items.some(i=>i.id===value))select.add(new Option('Недоступная запись · '+value,value));select.value=value;select.onchange=()=>change(select.value);wrap.append(select);parent.append(wrap);return select;}
 const editor=node('details','','example-editor');editor.open=!!state.exampleEditorOpen;editor.append(node('summary',form.id?'Редактировать проверочный пример':'Создать проверочный пример'));editor.ontoggle=()=>state.exampleEditorOpen=editor.open;section.append(editor);
 editor.append(node('p','Заявка и ожидание этой карточки сохраняются вместе. Начальные параметры взяты из произвольной заявки; ожидаемые задачи задайте по бизнес-требованию.','hint'));
 const storage=choice(editor,'Где сохранить пример',form.storage,[{id:'personal',name:'Личный — в этом браузере'},{id:'team',name:'Для команды — на сервере'}],v=>form.storage=v);storage.disabled=!!form.id;
 field(editor,'Название примера',form.title,v=>form.title=v);
 editor.append(node('h3','Заявка'));
 choice(editor,'Ресурс примера',form.request.resource_id,(g.resources||[]).filter(r=>r.requestable),v=>{form.request.resource_id=v;if(!availableAccessTypes(g,v).some(a=>a.id===form.request.access_type_id))form.request.access_type_id='';render();});
 choice(editor,'Получатель примера',form.request.requester_id,g.people||[],v=>form.request.requester_id=v);
 choice(editor,'Доступ примера',form.request.access_type_id,availableAccessTypes(g,form.request.resource_id),v=>form.request.access_type_id=v);
 field(editor,'Срок примера, дней',form.request.duration_days,v=>form.request.duration_days=v);
 field(editor,'Цель примера',form.request.purpose,v=>form.request.purpose=v);
 const absence=node('label','Виртуально отсутствующие в примере','field'),absSelect=node('select');absSelect.multiple=true;absSelect.setAttribute('aria-label','Виртуально отсутствующие в примере');for(const p of g.people||[])absSelect.add(new Option(p.name,p.id,false,form.virtual_ids.includes(p.id)));absSelect.onchange=()=>form.virtual_ids=[...absSelect.selectedOptions].map(o=>o.value);absence.append(absSelect);editor.append(absence);
 editor.append(action('Взять параметры произвольной заявки',()=>{form.request=currentRequest();form.virtual_ids=[...(state.testVirtualIDs||[])];render();}),node('h3','Ожидается'));
 choice(editor,'Ожидаемая готовность примера',form.state,[{id:'ready',name:'Маршрут должен быть готов'},{id:'unresolved',name:'Маршрут не должен быть построен'}],v=>{form.state=v;if(v==='unresolved')form.check_tasks=false;render();});
 if(form.state==='unresolved')field(editor,'Ожидаемый код причины',form.reason_code,v=>form.reason_code=v);
 field(editor,'Почему ожидается такой результат',form.note,v=>form.note=v);
 if(form.state==='ready')choice(editor,'Что сравнивать',form.check_tasks?'exact':'readiness',[{id:'readiness',name:'Только готовность — состав согласующих не проверяется'},{id:'exact',name:'Точный маршрут — этапы, задачи и согласующие'}],v=>{form.check_tasks=v==='exact';render();});
 if(!form.check_tasks)editor.append(node('p','Автоматически проверяются только готовность и код причины. Зелёный результат не подтверждает правильный состав согласующих.','order-warning'));
 const configured=(g.policies||[]).flatMap(p=>(p.tasks||[]).map(t=>({id:t.id,name:p.name+' · '+(g.roles?.find(r=>r.id===t.role_id)?.name||t.role_id)})));
 if(form.check_tasks){
  for(const [index,t] of form.tasks.entries()){
   const row=node('section','','subcard expected-task');row.append(node('h4','Ожидаемая задача '+(index+1)));
   choice(row,'Задача ожидания '+(index+1),t.task_id,configured,v=>t.task_id=v);
   field(row,'Номер этапа ожидания '+(index+1),t.stage,v=>t.stage=/^\d+$/.test(v)?Number(v):NaN);
   choice(row,'Ресурс согласования ожидания '+(index+1),t.resource_id,(g.resources||[]).filter(r=>r.requestable),v=>t.resource_id=v);
   choice(row,'Режим ожидания '+(index+1),t.mode,[{id:'any_one',name:'Достаточно одного'},{id:'all',name:'Нужны все'}],v=>t.mode=v);
   const people=node('label','Кандидаты ожидания '+(index+1),'field'),select=node('select');select.multiple=true;select.size=4;select.setAttribute('aria-label','Кандидаты ожидания '+(index+1));for(const p of g.people||[])select.add(new Option(p.name,p.id,false,t.candidate_ids.includes(p.id)));for(const id of t.candidate_ids)if(!g.people?.some(p=>p.id===id))select.add(new Option('Недоступный человек · '+id,id,true,true));select.onchange=()=>t.candidate_ids=[...select.selectedOptions].map(o=>o.value);people.append(select);row.append(people,action('Удалить ожидаемую задачу '+(index+1),()=>{form.tasks.splice(index,1);render();}));editor.append(row);
  }
  const add=action('Добавить ожидаемую задачу',()=>{form.tasks.push({task_id:'',resource_id:form.request.resource_id,stage:form.tasks.length+1,mode:'any_one',candidate_ids:[]});render();});add.disabled=form.tasks.length>=100;editor.append(add);
 }
 const save=action('Сохранить пример',async()=>{
  if(state.exampleSaving)return;
  try{
   const validation=buildTestRequest(form.request,g);if(!validation.request)throw new Error(Object.values(validation.errors).join(' '));
   const item=validateSharedScenario({id:form.id||scenarioID(),title:form.title.trim(),request:structuredClone(form.request),virtual_ids:[...form.virtual_ids],source:prepared.version_id,expectation:{state:form.state,reason_code:form.state==='unresolved'?form.reason_code.trim():'',note:form.note,check_tasks:form.check_tasks,tasks:form.check_tasks?structuredClone(form.tasks):[]}});
   const errors=scenarioCompatibility(item,g);if(Object.keys(errors).length)throw new Error(Object.values(errors).join(' '));
   state.exampleSaving=true;save.disabled=true;const submitted=JSON.stringify(form);
   if(form.storage==='personal'){
    const saved=localStorage.getItem(key),items=saved?validateScenarioFile(JSON.parse(saved)).map((x,i)=>({...x,id:x.id||'legacy-'+i})):[];
    if(form.id&&!items.some(x=>x.id===form.id))throw new Error('Пример удалён в другом окне.');persist(form.id?items.map(x=>x.id===form.id?item:x):[...items,item]);
   }else{
    const set=state.sharedScenarios;if(!set)throw new Error('Сначала прочитайте примеры команды.');
    if(form.base_revision!==set.revision)throw new Error('Набор команды изменился. Обновите примеры и подтвердите применение своих полей к новой ревизии.');
    if(form.id&&!set.scenarios.some(x=>x.id===form.id))throw new Error('Пример удалён коллегой.');
    const items=form.id?set.scenarios.map(x=>x.id===form.id?item:x):[...set.scenarios,item];
    state.sharedScenarios=await send('/admin/research-scenarios','PUT',{expected_revision:set.revision,scenarios:items});
   }
   if(state.exampleDraft===form&&JSON.stringify(form)===submitted)state.exampleDraft=fresh();else if(state.exampleDraft===form){form.id=item.id;form.base_revision=state.sharedScenarios?.revision??null;}
   message('Пример сохранён. Обязательные проверки публикации не изменились.');if(state.prepared===prepared)render();
  }catch(e){message('Пример не сохранён: '+e.message,'error');status.textContent=e.message;}finally{state.exampleSaving=false;save.disabled=false;}
 });editor.append(save,action('Отменить редактирование примера',()=>{state.exampleDraft=fresh();render();}),action('Применить мои поля к прочитанной ревизии команды',()=>{if(state.sharedScenarios){form.base_revision=state.sharedScenarios.revision;status.textContent='Проверьте поля. Следующее сохранение заменит выбранный пример в новой ревизии.';}}));
 section.append(list);
 function entries(){return [...personal.map(x=>({...x,storage:'personal'})),...(state.sharedScenarios?.scenarios||[]).map(x=>({...x,storage:'team'}))];}
 async function run(item){
  const resultKey=item.storage+':'+item.id;if(results[resultKey]?.pending)return;
  const snapshot=JSON.stringify(item),version=prepared.version_id;results[resultKey]={pending:true,version,snapshot};drawList();
  try{const built=buildTestRequest(item.request,g),errors=scenarioCompatibility(item,g);if(!built.request||Object.keys(errors).length)throw new Error(Object.values({...built.errors,...errors}).join(' '));const data=await send('/admin/versions/'+encodeURIComponent(version)+'/calculate','POST',{...built.request,virtual_absent_user_ids:item.virtual_ids});results[resultKey]={version,snapshot,result:data.result,comparison:compareScenarioExpectation(item.expectation,data.result)};}catch(e){results[resultKey]={version,snapshot,error:e.message};}
  if(section.isConnected)drawList();
 }
 function drawList(){
  list.replaceChildren();status.textContent=`Личных примеров: ${personal.length}. Для команды в доступной области: ${state.sharedScenarios?.scenarios.length??'набор читается'}.`;
  for(const item of entries()){
   const row=node('article','','subcard check-example');row.append(node('h3',item.title),node('p',item.storage==='personal'?'Личный · этот браузер':'Для команды · сервер','source-label'),node('p','Заявка: '+requestDescription(item.request,g)),node('strong','Ожидается: '+(item.expectation.state==='ready'?'готовый маршрут':'маршрут не построен · '+item.expectation.reason_code)),node('p',item.expectation.note));
   if(item.virtual_ids?.length)row.append(node('p','Виртуально отсутствуют: '+item.virtual_ids.map(id=>g.people?.find(p=>p.id===id)?.name||id).join(', ')));
   if(item.expectation.check_tasks)for(const task of item.expectation.tasks)row.append(node('p',expectedTaskLabel(task,g)));else row.append(node('p','Состав согласующих не проверяется — только готовность и код причины.','order-warning'));
   row.append(action('Проверить пример: '+item.title,()=>run(item)),action('Открыть заявку: '+item.title,()=>{state.testRequest=structuredClone(item.request);state.testVirtualIDs=[...item.virtual_ids];changeTestRequest('purpose',item.request.purpose||'');state.testExpectation=structuredClone(item.expectation);render();}),action('Редактировать пример: '+item.title,()=>{state.exampleDraft={...fresh(),id:item.id,storage:item.storage,title:item.title,request:structuredClone(item.request),virtual_ids:[...item.virtual_ids],...structuredClone(item.expectation),tasks:structuredClone(item.expectation.tasks||[]),base_revision:state.sharedScenarios?.revision??null};state.exampleEditorOpen=true;render();}));
   const value=results[item.storage+':'+item.id];
   if(value){if(value.version!==prepared.version_id||value.snapshot!==JSON.stringify(item))row.append(node('p','Результат относится к другой версии или прежним полям примера. Проверьте заново.','order-warning'));else if(value.pending)row.append(node('p','Проверяем пример…'));else if(value.error)row.append(node('p','Пример не проверен: '+value.error,'order-warning'));else{
    row.append(node('p',value.comparison.text,value.comparison.matched?'good':'order-warning'));if(renderRoute)renderRoute(row,value.result,g,'Получено');
    if(item.expectation.check_tasks){const actual=(value.result.Ready||[]).flatMap((stage,i)=>(stage.Tasks||[]).map(t=>({task_id:t.PolicyTaskID,resource_id:t.ApprovalResourceID,stage:i+1,mode:t.Mode,candidate_ids:t.CandidateUserIDs||[]})));
     for(const task of item.expectation.tasks)if(!actual.some(t=>t.task_id===task.task_id&&t.resource_id===task.resource_id))row.append(node('p','Отсутствует ожидаемая задача: '+expectedTaskLabel(task,g),'order-warning'));
     for(const task of actual)if(!item.expectation.tasks.some(t=>t.task_id===task.task_id&&t.resource_id===task.resource_id))row.append(node('p','Добавилась задача, которой нет в ожидании: '+expectedTaskLabel(task,g),'order-warning'));
     for(const expected of item.expectation.tasks){const received=actual.find(t=>t.task_id===expected.task_id&&t.resource_id===expected.resource_id);if(received&&(expected.stage!==received.stage||expected.mode!==received.mode||JSON.stringify([...expected.candidate_ids].sort())!==JSON.stringify([...received.candidate_ids].sort()))){row.append(node('p','Ожидалось: '+expectedTaskLabel(expected,g),'order-warning'),node('p','Получено: '+expectedTaskLabel(received,g),'order-warning'));}}
    }
   }}
   row.append(action('Удалить пример: '+item.title,async()=>{if(!confirm('Удалить пример «'+item.title+'»'+(item.storage==='team'?' для команды':' из этого браузера')+'?'))return;try{if(item.storage==='personal'){const saved=JSON.parse(localStorage.getItem(key));persist(validateScenarioFile(saved).map((x,i)=>({...x,id:x.id||'legacy-'+i})).filter(x=>x.id!==item.id));}else{const set=state.sharedScenarios;state.sharedScenarios=await send('/admin/research-scenarios','PUT',{expected_revision:set.revision,scenarios:set.scenarios.filter(x=>x.id!==item.id)});}drawList();}catch(e){message(e.message,'error');}}));list.append(row);
  }
 }
 const exportButton=action('Экспортировать личные примеры',()=>{const blob=new Blob([JSON.stringify({format_version:1,scenarios:personal},null,2)],{type:'application/json'}),url=URL.createObjectURL(blob),a=node('a');a.href=url;a.download='router-research-scenarios.json';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);});section.append(exportButton);
 const file=node('input');file.type='file';file.accept='application/json,.json';file.setAttribute('aria-label','Импортировать личные примеры');file.onchange=async()=>{try{const selected=file.files[0];if(!selected)return;if(selected.size>128*1024)throw new Error('Файл больше 128 КиБ.');const added=validateScenarioFile(JSON.parse(await selected.text())).map(x=>({...x,id:scenarioID()}));persist([...personal,...added]);drawList();}catch(e){message(e.message,'error');}};section.append(file);
 const batch=action('Проверить все видимые примеры',async()=>{if(state.examplesRunning)return;state.examplesRunning=true;batch.disabled=true;try{for(const item of entries()){if(!state.examplesRunning||state.prepared!==prepared||!section.isConnected)break;await run(item);}}finally{state.examplesRunning=false;batch.disabled=false;}});section.append(batch,action('Остановить проверку примеров',()=>{state.examplesRunning=false;}));
 drawList();if(!state.sharedScenarios)load();
}
