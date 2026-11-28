// Expectations are entered independently of the calculator's actual result.
export function validateExpectation(e){
 if(!e||!['ready','unresolved'].includes(e.state)||typeof e.note!=='string'||!e.note.trim()||e.note.length>4000||typeof e.reason_code!=='string'||e.reason_code.length>100)throw new Error('Задайте независимое ожидание и объяснение.');
 if(e.state==='unresolved'&&(!e.reason_code.trim()||e.check_tasks))throw new Error('Для неготового маршрута задайте код причины.');
 if(e.check_tasks){
  if(!Array.isArray(e.tasks)||!e.tasks.length||e.tasks.length>100)throw new Error('Для точного сравнения задайте от 1 до 100 ожидаемых задач.');
  for(const t of e.tasks)if(!t.task_id||!t.resource_id||!['any_one','all'].includes(t.mode)||!Number.isInteger(t.stage)||t.stage<1||t.stage>100||!Array.isArray(t.candidate_ids)||!t.candidate_ids.length||t.candidate_ids.length>200||new Set(t.candidate_ids).size!==t.candidate_ids.length)throw new Error('Для задачи выберите этап, роль, ресурс, режим и кандидатов.');
 }
 return e;
}
