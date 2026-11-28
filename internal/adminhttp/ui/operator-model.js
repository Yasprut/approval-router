import {requestCompatibility} from './research-model.js';
export const problemLabels={missing_role:'Нет людей для выбранной роли',empty_group:'Назначенная группа пуста',no_using_systems:'Нет использующих систем',using_order:'Не задан полный порядок использующих систем',no_area:'Правило пока не охватывает ресурсы',not_checked:'Источник правила не проверен'};
export function problemsFingerprint(graph,before){return JSON.stringify([graph,before]);}
export function bulkFingerprint(graph){return JSON.stringify([graph.resources,graph.roles,graph.people,graph.groups,graph.memberships,graph.assignments]);}
export function bulkAssignmentPlan(graph,resourceIDs,roleID,subjectKind,subjectID){
 const ids=[...new Set(resourceIDs)];
 if(!ids.length||ids.length>200||ids.some(id=>!(graph.resources||[]).some(r=>r.id===id)))throw new Error('Выберите от 1 до 200 существующих ресурсов.');
 if(!(graph.roles||[]).some(r=>r.id===roleID)||!['person','group'].includes(subjectKind)||!(graph[subjectKind==='group'?'groups':'people']||[]).some(s=>s.id===subjectID))throw new Error('Выберите роль и существующего человека или группу.');
 const existing=new Set((graph.assignments||[]).filter(a=>a.role_id===roleID&&a.subject_kind===subjectKind&&a.subject_id===subjectID).map(a=>a.resource_id));
 return {fingerprint:bulkFingerprint(graph),role_id:roleID,subject_kind:subjectKind,subject_id:subjectID,added:ids.filter(id=>!existing.has(id)),existing:ids.filter(id=>existing.has(id)),empty_group:subjectKind==='group'&&!(graph.memberships||[]).some(m=>m.group_id===subjectID)};
}
export function applyBulkAssignments(graph,plan,makeID){
 if(plan.fingerprint!==bulkFingerprint(graph))throw new Error('Каталог изменился. Обновите предварительный просмотр.');
 const fresh=bulkAssignmentPlan(graph,[...plan.added,...plan.existing],plan.role_id,plan.subject_kind,plan.subject_id);
 if(JSON.stringify(fresh)!==JSON.stringify(plan))throw new Error('Предварительный просмотр изменился.');
 const used=new Set((graph.assignments||[]).map(a=>a.id)),additions=plan.added.map(resource_id=>({id:makeID(),resource_id,role_id:plan.role_id,subject_kind:plan.subject_kind,subject_id:plan.subject_id}));
 for(const a of additions){if(!a.id||used.has(a.id))throw new Error('Не удалось создать уникальный ID назначения.');used.add(a.id);}
 (graph.assignments||=[]).push(...additions);return additions.length;
}
export function scenarioCompatibility(scenario,graph){
 const errors=requestCompatibility(scenario.request,scenario.virtual_ids||[],graph);
 if(scenario.expectation.check_tasks){
  const tasks=new Set((graph.policies||[]).flatMap(p=>(p.tasks||[]).map(t=>t.id)));
  if(scenario.expectation.tasks.some(t=>!tasks.has(t.task_id)||!(graph.resources||[]).some(r=>r.id===t.resource_id)||t.candidate_ids.some(id=>!(graph.people||[]).some(p=>p.id===id))))errors.expectation='Ожидаемая задача, ресурс согласования или человек отсутствует в снимке. Исправьте сценарий явно.';
 }
 return errors;
}
const taskKey=task=>JSON.stringify([task.task_id,task.resource_id,task.mode,task.stage,[...task.candidate_ids].sort()]);
export function compareScenarioExpectation(expected,result){
 const ready=!!result.Ready?.length&&!result.Reasons?.length;
 const readiness=expected.state==='ready'?ready:!ready&&result.Reasons?.some(r=>r.Code===expected.reason_code);
 if(!readiness)return {matched:false,text:'Готовность или код причины не соответствуют ожиданию.'};
 if(!expected.check_tasks)return {matched:true,text:'Готовность и код причины соответствуют ожиданию; состав задач проверьте по тексту.'};
 const actual=(result.Ready||[]).flatMap((stage,index)=>(stage.Tasks||[]).map(t=>({task_id:t.PolicyTaskID,resource_id:t.ApprovalResourceID,mode:t.Mode,stage:index+1,candidate_ids:t.CandidateUserIDs||[]}))).map(taskKey).sort();
 const wanted=(expected.tasks||[]).map(taskKey).sort();const matched=JSON.stringify(actual)===JSON.stringify(wanted);
 return {matched,text:matched?'Готовность, этапы, задачи, режимы и кандидаты соответствуют ожиданию.':`Состав задач, этапы, режимы или кандидаты не соответствуют ожиданию. Ожидалось задач: ${wanted.length}, получено: ${actual.length}.`};
}
