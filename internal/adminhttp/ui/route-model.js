import {resourcePath} from './graph-model.js';
// New previews render the persisted server difference, never recompute it.
export function reviewChanges(check) { return check.difference ? (check.difference.changes || []) : [{kind:"legacy"}]; }

export function replacementOrigins(task,graph) {
  // The first replacement step names the original absentee even for a chain.
  const originals=new Set();
  for(const candidate of task.Evidence||[])for(const path of candidate.Paths||[]){
    const step=path.find(step=>step.Kind==='replacement');
    const replacement=graph?.replacements?.find(item=>item.id===step?.ID);
    if(replacement)originals.add(replacement.person_id);
  }
  return [...originals];
}

export function taskRole(task,graph) {
  const roleIDs=new Set((task.Evidence||[]).flatMap(candidate=>(candidate.Paths||[]).flatMap(path=>path.filter(step=>step.Kind==='assignment').map(step=>graph?.assignments?.find(item=>item.id===step.ID)?.role_id))).filter(Boolean));
  return [...roleIDs].map(id=>graph?.roles?.find(role=>role.id===id)?.name||id).join(', ') || task.Name || 'Согласование';
}

export function conditionText(condition,graph) {
  if(!condition)return 'Условие недоступно в снимке';
  const name=(collection,id)=>graph?.[collection]?.find(item=>item.id===id)?.name||id||'не выбрано';
  const access=graph?.categories?.flatMap(category=>category.access_types||[]).find(item=>item.id===condition.value);
  const attribute=graph?.categories?.flatMap(category=>category.attributes||[]).find(item=>item.id===condition.attribute);
  const purpose=v=>graph?.purpose_values?.find(x=>x.id===v)?.name?`${graph.purpose_values.find(x=>x.id===v).name} (${v})`:v;
  const attrValue=v=>attribute?.values?.find(x=>x.id===v)?.name||v;
  const value=typeof condition.value==='boolean'?(condition.value?'да':'нет'):String(condition.value??'');
  switch(condition.kind){
    case 'category_eq':return `Категория = ${name('categories',condition.value)}`;
    case 'resource_eq':return `Ресурс = ${(resourcePath(graph,condition.value)||name('resources',condition.value))}`;
    case 'access_eq':return `Вид доступа = ${access?.name||value}`;
    case 'purpose_eq':return `Цель = ${purpose(value)}`;
    case 'duration_gt':return `Срок больше ${value} дней`;
    case 'resource_attr_eq':return `${attribute?.name||condition.attribute} = ${attrValue(value)}`;
    case 'access_in':return 'Вид доступа — одно из: '+(condition.value||[]).map(v=>graph?.categories?.flatMap(c=>c.access_types||[]).find(a=>a.id===v)?.name||v).join(', ');
    case 'purpose_in':return 'Цель — одна из: '+(condition.value||[]).map(purpose).join(', ');
    case 'duration_gte':return `Срок не меньше ${value} дней`;
    case 'duration_lte':return `Срок не больше ${value} дней`;
    case 'resource_attr_in':return `${attribute?.name||condition.attribute} — одно из: ${(condition.value||[]).map(attrValue).join(', ')}`;
    case 'resource_attr_gte':return `${attribute?.name||condition.attribute} не меньше ${value}`;
    case 'resource_attr_lte':return `${attribute?.name||condition.attribute} не больше ${value}`;
    case 'resource_attr_present':return `${attribute?.name||condition.attribute}: значение указано`;
    case 'resource_attr_absent':return `${attribute?.name||condition.attribute}: значение не указано`;
    default:return `Условие ${condition.kind}`;
  }
}

export function configuredTaskLabel(policy,task,graph) {
  const index=policy.tasks.findIndex(item=>item.id===task.id)+1;
  return `${policy.name} · задача ${index} · ${graph.roles?.find(role=>role.id===task.role_id)?.name||'роль не выбрана'} · ${task.mode==='all'?'все':'один'} · ${task.source==='reverse_uses'?'использующие системы':'целевой ресурс'}`;
}

export function positionChoices(graph,source){
  const kind=source==='reverse_uses'?'reverse_uses_sequence':'parallel',positions=new Map();
  for(const layout of graph.layouts||[])for(const [index,position] of (layout.positions||[]).entries()){
    if(position.kind!==kind)continue;
    if(!positions.has(position.id))positions.set(position.id,[]);
    positions.get(position.id).push(`${layout.name} · ${position.name||'Этап '+(index+1)}`);
  }
  return [...positions].map(([id,labels])=>({id,name:`${labels.join(' / ')} · ${kind==='parallel'?'параллельно':'использующие системы'}`}));
}
