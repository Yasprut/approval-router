// These helpers describe saved configuration, never decide a working route.
export function potentialLayouts(graph,research,policyID){
 if(research?.selection?.policy_id===policyID)return (graph.layouts||[]).filter(layout=>research.layouts.find(item=>item.layout_id===layout.id)?.status==='compatible');
 if(!research)return [];
 if(!research.complete)return (graph.layouts||[]).filter(layout=>research.pairs?.some(pair=>pair.policy_ids.includes(policyID)&&pair.layout_ids.includes(layout.id)));
 const ids=new Set(research.pairs.filter(pair=>pair.policy_ids.includes(policyID)).flatMap(pair=>pair.layout_ids));
 return (graph.layouts||[]).filter(layout=>ids.has(layout.id));
}
export function positionReferences(graph,positionID){
 return {layouts:(graph.layouts||[]).filter(layout=>layout.positions?.some(p=>p.id===positionID)),policies:(graph.policies||[]).filter(policy=>policy.tasks?.some(t=>t.position===positionID))};
}
export function insertSharedPosition(graph,layoutIDs,position,afterID=''){
 const selected=(graph.layouts||[]).filter(layout=>layoutIDs.includes(layout.id));
 if(!selected.length||selected.length!==new Set(layoutIDs).size)throw new Error('Выберите существующие схемы для нового этапа.');
 if(selected.some(layout=>layout.positions?.some(p=>p.id===position.id)))throw new Error('Этот этап уже есть в выбранной схеме.');
 if(afterID&&selected.some(layout=>!layout.positions?.some(p=>p.id===afterID)))throw new Error('Не во всех выбранных схемах есть этап, после которого нужно вставить новый. Выберите другие схемы или явное добавление в конец.');
 for(const layout of selected){layout.positions||=[];const at=afterID?layout.positions.findIndex(p=>p.id===afterID)+1:layout.positions.length;layout.positions.splice(at,0,{...position});}
}
