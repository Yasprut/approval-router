import {positionChoices,configuredTaskLabel} from './route-model.js';
import {commonPositionChoices} from './common-requirements.js';

export function assignedLayout(graph,resourceID,accessID){
 const resource=graph.resources?.find(r=>r.id===resourceID);
 return resource?.access_layout_ids?.[accessID]||resource?.layout_id||'';
}
export function suggestedLayout(graph,categoryID){return graph.categories?.find(c=>c.id===categoryID)?.default_layout_id||'';}
export function placementChoices(graph,research,source,policyID){
 const layouts=research?.selection?.policy_id===policyID?(graph.layouts||[]).filter(l=>research.layouts?.some(x=>x.layout_id===l.id&&x.status==='compatible')):[];
 return [...positionChoices({...graph,layouts},source),...(source==='target'?commonPositionChoices(graph,source).map(p=>({...p,name:p.name+' · общий параллельный этап'})):[])];
}
export function exceptionChoices(graph,research,selected=[]){
 const statuses=new Map((research?.items||[]).map(x=>[x.policy_id,x]));
 const rows=(graph.policies||[]).filter(p=>p.id!==research?.policy_id).flatMap(policy=>(policy.tasks||[]).map(task=>({policy,task,status:statuses.get(policy.id)?.status||'unknown',name:configuredTaskLabel(policy,task,graph)})));
 return {available:rows.filter(x=>x.status==='interacts'),unknown:rows.filter(x=>x.status==='unknown'),saved:rows.filter(x=>selected.includes(x.task.id)&&x.status!=='interacts')};
}
// All editor research shares the existing one-operation admission limit.
// Aborted queued work never reaches the server; failures do not poison the queue.
export function createResearchQueue(send){
 let tail=Promise.resolve();
 return (path,method,body,options={})=>{
  const job=tail.catch(()=>{}).then(()=>{
   if(options.signal?.aborted)throw new DOMException('Отменено','AbortError');
   return send(path,method,body,options);
  });
  tail=job.catch(()=>{});return job;
 };
}
