import {validateExpectation} from './scenario-format.js';
import {buildTestRequest} from './form-state.js';
export function requestCompatibility(request,virtualIDs,graph){
  const errors={};
  if(!graph.people?.some(x=>x.id===request.requester_id))errors.requester_id='Получатель отсутствует в этом снимке. Выберите его явно.';
  const resource=graph.resources?.find(x=>x.id===request.resource_id&&x.requestable);
  if(!resource)errors.resource_id='Ресурс удалён или доступ к нему больше не запрашивается. Прежний ID сохранён для исправления.';
  const category=graph.categories?.find(x=>x.id===resource?.category_id);
  if(!category?.access_types?.some(x=>x.id===request.access_type_id)||resource?.disabled_access_type_ids?.includes(request.access_type_id))errors.access_type_id='Прежний вид доступа недоступен в этом снимке. Выберите его явно.';
  if(virtualIDs.length>32||virtualIDs.some(id=>!graph.people?.some(p=>p.id===id)))errors.virtual_absent_user_ids='Виртуальный список содержит отсутствующего в снимке человека или более 32 людей. Исправьте выбор.';
  return errors;
}
// This is observation of a finite suite, not a proof of policy coverage. In
// particular a ready task does not prove duration boundaries or exceptions.
export function coverageAdvice(graph,suite,preview){
  const requests=new Set((suite?.checks||[]).map(c=>c.request.resource_id));
  const observed=new Set((preview?.cases||[]).flatMap(c=>(c.candidate?.Ready||[]).flatMap(stage=>(stage.Tasks||[]).map(task=>task.PolicyID))));
  return {resources:(graph.resources||[]).filter(r=>r.requestable&&!requests.has(r.id)),policies:preview?(graph.policies||[]).filter(p=>!observed.has(p.id)):null};
}
export function validateScenarioFile(value){
  if(value?.format_version!==1||!Array.isArray(value.scenarios)||value.scenarios.length>50)throw new Error('Ожидается файл формата 1, не более 50 сценариев.');
  return value.scenarios.map(item=>{
    if(!item||typeof item.title!=='string'||!item.title.trim()||item.title.length>200||!item.request||!['ready','unresolved'].includes(item.expectation?.state)||typeof item.expectation.note!=='string'||!item.expectation.note.trim()||item.expectation.note.length>4000||typeof item.expectation.reason_code!=='string'||item.expectation.reason_code.length>100)throw new Error('Сценарий должен иметь название, заявку и независимое ожидание.');
    const request={};for(const key of ['requester_id','resource_id','access_type_id','purpose','duration_days']){const raw=item.request[key]??'';if(typeof raw!=='string'||raw.length>1000)throw new Error('Поля заявки должны быть строками не длиннее 1000 символов.');request[key]=raw;}
    const virtualIDs=item.virtual_ids||[];if(!Array.isArray(virtualIDs)||virtualIDs.length>32||new Set(virtualIDs).size!==virtualIDs.length||virtualIDs.some(x=>typeof x!=='string'||!x||x.length>1000))throw new Error('Некорректный список виртуальных отсутствий.');
    // Parse numeric input without silently normalizing invalid scenarios.
    const duration=buildTestRequest(request,{people:[{id:request.requester_id}],resources:[{id:request.resource_id,requestable:true,category_id:'scenario'}],categories:[{id:'scenario',access_types:[{id:request.access_type_id}]}]});
    if(!duration.request||!request.requester_id||!request.resource_id||!request.access_type_id)throw new Error('Некорректные параметры заявки.');
    validateExpectation(item.expectation);
    return {...(typeof item.id==='string'?{id:item.id}:{}),title:item.title.trim(),request,virtual_ids:[...virtualIDs],expectation:{state:item.expectation.state,note:item.expectation.note,reason_code:item.expectation.reason_code,...(typeof item.expectation.check_tasks==='boolean'?{check_tasks:item.expectation.check_tasks,tasks:item.expectation.check_tasks?structuredClone(item.expectation.tasks):[]}:{})},source:typeof item.source==='string'?item.source.slice(0,1000):''};
  });
}
