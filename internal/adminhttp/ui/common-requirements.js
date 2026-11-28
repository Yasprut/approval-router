// These helpers describe configured placement. Applicability remains in Rego.
export const commonPhases=[{id:'before_local',name:'Общее начало — до локальных этапов'},{id:'after_local',name:'Общее завершение — после локальных этапов'}];
export const protectedLabel='Защищённая политика';
export function configuredStages(graph,layout){
 const stages=graph.common_stages||[];
 return [...stages.filter(s=>s.phase==='before_local').map(s=>({...s,common:true})),...(layout?.positions||[]),...stages.filter(s=>s.phase==='after_local').map(s=>({...s,common:true}))];
}
export function commonPositionChoices(graph,source){
 const kind=source==='reverse_uses'?'reverse_uses_sequence':'parallel';
 return (graph.common_stages||[]).filter(s=>s.kind===kind).map(s=>({id:s.id,name:`${s.name} · ${commonPhases.find(p=>p.id===s.phase)?.name||s.phase}`}));
}
export function protectedExclusions(graph,policy){
 const ids=new Set(policy.exclude_task_ids||[]);
 return (graph.policies||[]).filter(p=>p.protected).flatMap(p=>(p.tasks||[]).filter(t=>ids.has(t.id)).map(task=>({policy:p,task})));
}
