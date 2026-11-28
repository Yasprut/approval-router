import {resourcePath} from './graph-model.js';
export function impactRows(report,filter,query='',graph={}){
 const search=query.toLocaleLowerCase('ru');return (report?.rows||[]).filter(row=>{
  if(filter==='changed'&&!row.difference?.structural)return false;
  if(filter==='unresolved'&&row.before.status!=='unresolved'&&row.after.status!=='unresolved')return false;
  if(filter==='failed'&&!row.failed)return false;
  if(filter==='renamed'&&!row.difference?.changes?.some(c=>c.kind==='name'))return false;
  if(filter==='pairs'&&row.before.status===row.after.status)return false;
  const resource=resourcePath(graph,row.request.resource_id)||'';
  const access=graph.categories?.flatMap(c=>c.access_types||[]).find(a=>a.id===row.request.access_type_id)?.name||'';
  const purpose=graph.purpose_values?.find(p=>p.id===row.request.purpose)?.name||'';
  return !search||JSON.stringify([resource,access,purpose,row.request,row.before.status,row.after.status]).toLocaleLowerCase('ru').includes(search);
 });
}
export function basisGraph(graph,task,target){
 const ids={assignments:new Set(),memberships:new Set(),replacements:new Set()};
 for(const c of task.Evidence||[])for(const path of c.Paths||[])for(const s of path){const collection={assignment:'assignments',membership:'memberships',replacement:'replacements'}[s.Kind];if(collection)ids[collection].add(s.ID);}
 const assignments=(graph.assignments||[]).filter(a=>ids.assignments.has(a.id)),memberships=(graph.memberships||[]).filter(m=>ids.memberships.has(m.id)),replacements=(graph.replacements||[]).filter(r=>ids.replacements.has(r.id));
 const resources=new Set([target,task.ApprovalResourceID]),people=new Set(task.CandidateUserIDs||[]),groups=new Set();
 for(const a of assignments){resources.add(a.resource_id);(a.subject_kind==='person'?people:groups).add(a.subject_id)}
 for(const m of memberships){groups.add(m.group_id);people.add(m.person_id)}
 for(const r of replacements){people.add(r.person_id);people.add(r.replacement_person_id)}
 const configured=graph.policies?.flatMap(p=>p.tasks||[]).find(t=>t.id===task.PolicyTaskID);
 const uses=configured?.source==='reverse_uses'?(graph.uses||[]).filter(u=>u.provider_id===target&&u.consumer_id===task.ApprovalResourceID):[];
 return {...graph,resources:(graph.resources||[]).filter(r=>resources.has(r.id)).map(r=>({...r,parent_id:''})),people:(graph.people||[]).filter(p=>people.has(p.id)),groups:(graph.groups||[]).filter(g=>groups.has(g.id)),assignments,memberships,replacements,uses};
}
export const traceLabels={original_available:'Исходный кандидат доступен',original_absent:'Исходный кандидат отсутствует',any_replacements_skipped:'Есть доступный исходный кандидат: замены ANY не запускались',all_replacement_obligation:'Отдельное обязательство замены отсутствующего владельца ALL',replacement_step:'Проверен способ замены',empty_branch:'Пустая ветвь замены',cycle:'Цикл: повторный узел пропущен',no_template:'Шаблон замены не задан',replacement_available:'Доступная замена',replacement_absent:'Замена тоже отсутствует',replacement_step_succeeded:'Первый успешный способ замены',no_substitute:'Замена не найдена',no_candidates:'Для роли нет кандидатов'};
