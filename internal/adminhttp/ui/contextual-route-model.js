import {configuredStages} from './common-requirements.js';
import {usingSystems,hasCompleteOrder} from './workspace-model.js';

// Applicability is supplied by the server. This module only composes saved
// positions and never infers matches, exclusions or available people.
export function contextualSequence(graph,layout,research,resourceID=''){
 const inspected=research?.layouts?.find(item=>item.layout_id===layout.id);
 const statuses=new Map((inspected?.policies||[]).map(item=>[item.policy_id,item]));
 const entries=(graph.policies||[]).filter(policy=>statuses.get(policy.id)?.status!=='incompatible').flatMap(policy=>(policy.tasks||[]).map(task=>({policy,task,compatibility:statuses.get(policy.id)||{status:'unknown',complete:false}})));
 const positions=configuredStages(graph,layout),positionIDs=new Set(positions.map(p=>p.id));
 const stages=[];
 for(const position of positions){
  const tasks=entries.filter(item=>item.compatibility.status==='compatible'&&item.task.position===position.id);
  if(position.common&&!tasks.length)continue;
  if(position.kind==='reverse_uses_sequence'&&resourceID){
   const uses=usingSystems(graph,resourceID);
   if(uses.length&&hasCompleteOrder(uses)){
    for(const use of [...uses].sort((a,b)=>a.order-b.order))stages.push({position,tasks,approvalResourceID:use.consumer_id});
   }else stages.push({position,tasks,problem:uses.length?'Полный порядок использующих ресурсов не задан. Исправьте его в карточке целевого ресурса.':'Использующие ресурсы не заданы. Точный расчёт объяснит готовность задачи.'});
  }else stages.push({position,tasks,problem:position.kind==='reverse_uses_sequence'?'Каждая использующая система даст отдельный последовательный этап. Выберите ресурс просмотра, чтобы увидеть его порядок.':''});
 }
 return {stages,unplaced:entries.filter(item=>item.compatibility.status==='compatible'&&!positionIDs.has(item.task.position)),unknown:entries.filter(item=>item.compatibility.status==='unknown'),layout:inspected,exceptions:(graph.policies||[]).filter(p=>p.exclude_task_ids?.length&&statuses.get(p.id)?.status!=='incompatible')};
}

export function routeContextInput(graph,owner,kind,view){
 return {graph,layout_id:kind==='layouts'?owner.id:'',policy_id:kind==='policies'?owner.id:'',resource_id:view.resource||'',access_id:view.access||''};
}

// One debounce, one in-flight request. A late response can only update its own
// input key. Full graph identity includes assignments, order and placement.
export function createRouteResearch({send,onChange,delay=350,path='/admin/policy-context'}){
 let key='',input=null,timer=null,controller=null,run=0,current={key:'',pending:false,result:null,error:''};
 const notify=()=>onChange?.(current);
 const refresh=async(attempt=0)=>{
  clearTimeout(timer);timer=null;controller?.abort();controller=new AbortController();
  const token=++run,requestKey=key,source=structuredClone(input),signal=controller.signal;
  current={key,pending:true,result:null,error:''};notify();
  try{const result=await send(path,'POST',source,{signal});
   if(token!==run||key!==requestKey)return;
   current={key,pending:false,result,error:''};
  }catch(error){
   if(token!==run||signal.aborted)return;
   // Bounded admission retry does not change server capacity. Preserve unknown
   // state while an explicit save or another editor is finishing its operation.
   if(attempt<2&&error.message.includes('concurrent operation limit')){timer=setTimeout(()=>refresh(attempt+1),600);return;}
   current={key,pending:false,result:null,error:'Исследование не завершено: '+error.message};
  }
  if(token===run)notify();
 };
 return {
  sync(next){const nextKey=JSON.stringify(next);if(nextKey===key)return current;
   key=nextKey;input=next;run++;controller?.abort();clearTimeout(timer);
   current={key,pending:true,result:null,error:''};timer=setTimeout(refresh,delay);notify();return current;
  },
  get snapshot(){return current;},refresh,
  clear(){run++;clearTimeout(timer);controller?.abort();key='';input=null;current={key:'',pending:false,result:null,error:''};},
 };
}
