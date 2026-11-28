// Context choices describe catalog fields; Rego remains the scope evaluator.
import {descendants} from './graph-model.js';
export function scopedCategories(graph,owner){
 const resourceID=owner.conditions?.find(c=>c.kind==='resource_eq')?.value;
 const resource=graph.resources?.find(r=>r.id===resourceID);
 const categoryID=owner.conditions?.find(c=>c.kind==='category_eq')?.value||resource?.category_id;
 const boundary=owner.resource_scope?descendants(graph,owner.resource_scope.root_id):null;
 const categoryIDs=boundary?new Set((graph.resources||[]).filter(r=>boundary.has(r.id)).map(r=>r.category_id)):null;
 return (graph.categories||[]).filter(c=>(!categoryID||c.id===categoryID)&&(!categoryIDs||categoryIDs.has(c.id)));
}
export function attributeChoices(graph,owner){
 return scopedCategories(graph,owner).flatMap(category=>(category.attributes||[]).map(a=>({...a,id:JSON.stringify([category.id,a.id,a.kind]),attributeID:a.id,categoryID:category.id,name:`${category.name} · ${a.name} (${a.kind})`})));
}
export function conditionAttributeChoice(graph,owner,condition){
 const kind=(condition.kind||'').endsWith('_present')||(condition.kind||'').endsWith('_absent')?null:condition.kind==='resource_attr_in'?'string':typeof condition.value==='number'?'integer':typeof condition.value==='boolean'?'boolean':'string';
 return attributeChoices(graph,owner).find(a=>a.attributeID===condition.attribute&&(!kind||a.kind===kind));
}
export function accessChoices(graph,owner){
 const r=graph.resources?.find(r=>r.id===owner.conditions?.find(c=>c.kind==='resource_eq')?.value);
 const found=new Map();for(const c of scopedCategories(graph,owner))for(const a of c.access_types||[])if(!r?.disabled_access_type_ids?.includes(a.id)){
  const prior=found.get(a.id);found.set(a.id,{id:a.id,name:prior?`${prior.name} / ${c.name} · ${a.name}`:`${c.name} · ${a.name}`});
 }return [...found.values()];
}
export function resourceChoices(graph,owner){
 const categories=owner.conditions?.filter(c=>c.kind==='category_eq').map(c=>c.value)||[];
 const boundary=owner.resource_scope?descendants(graph,owner.resource_scope.root_id):null;
 return (graph.resources||[]).filter(r=>(!boundary||boundary.has(r.id))&&(!categories.length||categories.every(id=>r.category_id===id)));
}

// Only field validity belongs here. Whether a valid condition applies remains
// exclusively in Rego; no local policy matching or inheritance is introduced.
export function conditionIssues(graph,owner){
 const issues={},conditions=owner.conditions||[];
 const categoryIDs=conditions.filter(c=>c.kind==='category_eq').map(c=>c.value);
 const resourceIDs=conditions.filter(c=>c.kind==='resource_eq').map(c=>c.value);
 const categories=scopedCategories(graph,owner),resource=graph.resources?.find(r=>r.id===resourceIDs[0]);
 for(const [index,c] of conditions.entries()){
  let issue='';
  if(c.kind==='category_eq'&&!graph.categories?.some(x=>x.id===c.value))issue='Выберите категорию.';
  if(c.kind==='resource_eq'&&!graph.resources?.some(x=>x.id===c.value))issue='Выберите ресурс.';
  if(c.kind==='resource_eq'&&owner.resource_scope&&!descendants(graph,owner.resource_scope.root_id).has(c.value))issue='Ресурс вне общего корня области. Прежнее условие сохранено для исправления.';
  if(c.kind==='resource_eq'&&resource&&categoryIDs.some(id=>id!==resource.category_id))issue='Ресурс не относится к выбранной категории. Прежний выбор сохранён; выберите совместимый ресурс.';
  if(c.kind==='category_eq'&&(new Set(categoryIDs).size>1||(resource&&resource.category_id!==c.value)))issue='Категория противоречит другим условиям области. Верните область или явно исправьте условие.';
  if(c.kind==='resource_eq'&&new Set(resourceIDs).size>1)issue='Два разных ресурса не могут одновременно быть целью одной заявки.';
  if(['access_eq','access_in'].includes(c.kind)&&(!((c.kind==='access_in'?c.value:[c.value])||[]).length||(c.kind==='access_in'?!Array.isArray(c.value):false)||(c.kind==='access_in'?c.value:[c.value]).some(v=>!accessChoices(graph,owner).some(x=>x.id===v))))issue='Этот вид доступа недоступен в выбранной области. Выберите совместимый доступ или удалите условие.';
  if(c.kind==='purpose_eq'&&(typeof c.value!=='string'||!c.value.trim()))issue='Заполните код цели.';
  if(c.kind.startsWith('duration_')&&(!Number.isSafeInteger(c.value)||c.value<0||c.value>4294967295))issue='Порог срока должен быть целым числом от 0 до 4 294 967 295.';
  if(['purpose_in','access_in','resource_attr_in'].includes(c.kind)&&(!Array.isArray(c.value)||!c.value.length||c.value.length>32||new Set(c.value).size!==c.value.length||c.value.some(v=>typeof v!=='string'||(c.kind!=='resource_attr_in'&&!v.trim()))))issue='Выберите от 1 до 32 разных значений.';
  if(c.kind.startsWith('resource_attr_')){
   const attrs=categories.flatMap(x=>x.attributes||[]).filter(x=>x.id===c.attribute);
   const valid=attrs.some(x=>c.kind.endsWith('_present')||c.kind.endsWith('_absent')?c.value===null:c.kind==='resource_attr_in'?x.kind==='string'&&Array.isArray(c.value)&&c.value.every(v=>typeof v==='string'):['resource_attr_gte','resource_attr_lte'].includes(c.kind)?x.kind==='integer'&&Number.isSafeInteger(c.value):x.kind==='integer'?Number.isSafeInteger(c.value):x.kind==='boolean'?typeof c.value==='boolean':typeof c.value==='string');
   if(!valid)issue=attrs.length&&attrs.every(x=>x.kind==='integer')?'Введите целое число от −9 007 199 254 740 991 до 9 007 199 254 740 991.':'Атрибут или тип значения несовместим с областью. Выберите определение заново; прежнее значение сохранено.';
   const values=c.kind==='resource_attr_eq'?[c.value]:c.kind==='resource_attr_in'?c.value:null;
   if(valid&&values&&!attrs.some(a=>values.every(v=>!a.restrict_values||(a.values||[]).some(x=>x.id===v))))issue='Значение отсутствует в списке вариантов атрибута. Выберите вариант или исправьте справочник.';
  }
  if(issue)issues['condition:'+index]=`Условие ${index+1}: ${issue}`;
 }
 return issues;
}
export function ownerContext(owner,graph){
 const resource=owner.conditions?.find(c=>c.kind==='resource_eq')?.value||'';
 const category=owner.conditions?.find(c=>c.kind==='category_eq')?.value||'';
 return {resource,category:resource?'':category};
}
export function contextIDs(result,kind='policy_ids'){
 return new Set((result?.pairs||[]).flatMap(pair=>pair[kind]||[]));
}
export function conditionFingerprint(graph){
 return JSON.stringify(graph);
}
