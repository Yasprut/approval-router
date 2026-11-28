// Assignment availability is independent of holidays and allowed replacement
// chains. Area membership remains a server/Rego decision.
export function roleFingerprint(graph,policy,source){
 return JSON.stringify({semantics:graph.policy_semantics_version,categories:graph.categories?.map(c=>({id:c.id,access_types:c.access_types?.map(a=>a.id),attributes:c.attributes?.map(a=>({id:a.id,kind:a.kind,restrict_values:a.restrict_values,values:a.values?.map(v=>v.id)}))})),
  resources:graph.resources?.map(({id,parent_id,category_id,attributes,requestable,disabled_access_type_ids})=>({id,parent_id,category_id,attributes,requestable,disabled_access_type_ids})),
  roles:graph.roles?.map(x=>x.id),people:graph.people?.map(x=>x.id),groups:graph.groups?.map(x=>x.id),assignments:graph.assignments,memberships:graph.memberships,uses:graph.uses,
  conditions:policy.conditions,scope:policy.resource_scope,source});
}
export function roleState(report,roleID){
 const role=report?.roles?.find(x=>x.id===roleID);
 if(!report?.complete||!role)return 'unknown';
 if(!report.target_count)return 'no_area';
 if(role.examined_targets!==report.target_count)return 'unknown';
 if(role.covered_targets===report.target_count)return 'all';
 if(role.covered_bindings>0)return 'partial';
 return 'none';
}
export function canChooseRole(report,roleID){
 const status=roleState(report,roleID);
 return !report?.exact_resource_id||status==='all';
}
export function createRoleResearch({getGraph,identity,send}){
 const cache=new Map();
 const key=(policy,source)=>JSON.stringify(identity())+'\n'+roleFingerprint(getGraph(),policy,source);
 return {
  peek(policy,source){return cache.get(key(policy,source));},
  clear(){cache.clear();},
  async load(policy,source,{refresh=false}={}){
   const k=key(policy,source);if(refresh)cache.delete(k);
   if(!cache.has(k)){
    const graph=structuredClone(getGraph()),area={conditions:structuredClone(policy.conditions||[]),resource_scope:policy.resource_scope?structuredClone(policy.resource_scope):undefined};
    const entry={pending:true,report:null,error:''};cache.set(k,entry);
    while(cache.size>32)cache.delete(cache.keys().next().value);
    entry.promise=send('/admin/approver-roles','POST',{graph,policy:area,source}).then(report=>{entry.report=report;return report;}).catch(error=>{entry.error=error.message;throw error;}).finally(()=>entry.pending=false);
   }
   return cache.get(k).promise;
  }
 };
}
