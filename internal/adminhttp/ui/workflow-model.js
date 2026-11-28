// Status depends on the exact draft revision, never on the existence of an old preview.
export function workflowState({draft,dirty,prepared,preview,previewFreshness}){
 const preparedCurrent=!!draft&&!dirty&&prepared?.source?.draft_id===draft.id&&prepared.source.draft_revision===draft.revision;
 const checked=preparedCurrent&&preview?.candidate_version_id===prepared.version_id&&preview.passed;
 const published=checked&&!!preview.published_at;
 const stale=checked&&!published&&(previewFreshness==null||previewFreshness.stale_reasons?.length>0);
 return {preparedCurrent,checked,published,stale,step:published?4:checked&&!stale?3:preparedCurrent?2:!dirty&&draft?1:0};
}
export const staleLabels={active_version_changed:'изменилась опубликованная версия',availability_changed:'изменилась доступность людей',business_date_changed:'наступила другая дата',suite_changed:'изменился обязательный набор заявок',draft_changed:'черновик уже изменён'};
export function quickRequests(graph,resourceID,accessID){
 const items=[...(graph.policies||[]),...(graph.layouts||[])],durations=new Set(),purposes=new Set();
 for(const item of items)for(const c of item.conditions||[]){
  if(c.kind.startsWith('duration_'))for(const n of [c.value-1,c.value,c.value+1])if(Number.isInteger(n)&&n>0&&n<=4294967295)durations.add(n);
  if(c.kind==='purpose_eq')purposes.add(c.value);
  if(c.kind==='purpose_in')for(const p of c.value||[])purposes.add(p);
 }
 return [{label:'Без срока и цели',duration_days:'',purpose:''},...[...durations].sort((a,b)=>a-b).map(n=>({label:`Срок ${n} дней`,duration_days:String(n),purpose:''})),...[...purposes].sort().map(p=>({label:`Цель ${p}`,duration_days:'',purpose:p}))];
}
