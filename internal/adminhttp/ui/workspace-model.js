import {resourcePath,descendants,validateRelation} from './graph-model.js';
import {conditionIssues} from './policy-context.js';
import {protectedExclusions} from './common-requirements.js';
import {scopeIssues} from './resource-scope.js';

export const MAIN_SECTIONS=[['home','Конфигурации'],['catalog','Каталог и граф'],['rules','Правила маршрута'],['review','Проверки'],['cabinet','Предложения (PR)'],['responsibility','Мои области'],['absences','Доступность']];
export const CATALOG_PAGES=['resources','people','groups','categories','roles','memberships','assignments','uses','replacements','graph'];
export const RULE_PAGES=['layouts','policies','common_stages','replacement_templates'];
export const sectionFor=page=>CATALOG_PAGES.includes(page)?'catalog':RULE_PAGES.includes(page)?'rules':page;
export const defaultPage=section=>({catalog:'resources',rules:'policies'})[section]||section;

export function workspaceURL({page,entity='',draft='',version='',prepared='',preview='',impact='',contextResource='',contextCategory='',pr=''}) {
  const section=sectionFor(page),parts=[section];
  if(section==='catalog'||section==='rules')parts.push(page);
  if(entity)parts.push(entity);
  const query=new URLSearchParams();
  if(draft)query.set('draft',draft);
  if(page==='cabinet'&&pr)query.set('pr',pr);
  if(contextResource)query.set('context_resource',contextResource);
  if(contextCategory)query.set('context_category',contextCategory);
  if(version&&page==='graph')query.set('version',version);
  if(prepared&&page==='review')query.set('prepared',prepared);
  if(preview&&page==='review')query.set('preview',preview);
 if(impact&&page==='review')query.set('impact',impact);
  return '#/'+parts.map(encodeURIComponent).join('/')+(query.size?'?'+query.toString():'');
}
export function parseWorkspaceURL(hash) {
  try {
    if(!hash.startsWith('#/'))return null;
    const [path,query='']=hash.slice(2).split('?'),parts=path.split('/').map(decodeURIComponent);
    if(!MAIN_SECTIONS.some(([key])=>key===parts[0]))return null;
    const page=['catalog','rules'].includes(parts[0])?(parts[1]||defaultPage(parts[0])):parts[0];
    if(sectionFor(page)!==parts[0])return null;
    const params=new URLSearchParams(query);
    return {page,...(page==='cabinet'?{pr:params.get('pr')||''}:{}),entity:parts[2]||'',draft:params.get('draft')||'',version:page==='graph'?params.get('version')||'':'',prepared:params.get('prepared')||'',preview:params.get('preview')||'',impact:params.get('impact')||'',...(params.has('context_resource')?{contextResource:params.get('context_resource')}:{}),...(params.has('context_category')?{contextCategory:params.get('context_category')}: {})};
  } catch {return null;}
}
export function optionLabel(graph,collection,record) {
  if(collection==='resources'){
    const path=resourcePath(graph,record.id);
    return (graph.resources||[]).filter(item=>resourcePath(graph,item.id)===path).length>1?`${path} · ${record.id}`:path;
  }
  const duplicates=(graph[collection]||[]).filter(item=>item.name===record.name);
  return duplicates.length>1?`${record.name} · ${record.id}`:record.name||record.id;
}
export function matchesRecord(graph,collection,record,query) {
  return `${optionLabel(graph,collection,record)} ${record.id}`.toLocaleLowerCase('ru').includes(query.trim().toLocaleLowerCase('ru'));
}
export function possibleParents(graph,resourceID) {
  const excluded=descendants(graph,resourceID);
  return (graph.resources||[]).filter(record=>!excluded.has(record.id));
}
export function usingSystems(graph,providerID) {
  return (graph.uses||[]).filter(use=>use.provider_id===providerID).sort((a,b)=>(a.order||Infinity)-(b.order||Infinity)||a.id.localeCompare(b.id));
}
export function hasCompleteOrder(uses) {
  return uses.every(use=>Number.isSafeInteger(use.order)&&use.order>0)&&new Set(uses.map(use=>use.order)).size===uses.length;
}
// Ordering is applied only by an explicit operator action, never on render.
export function setUsingOrder(uses) {uses.forEach((use,index)=>use.order=index+1);}
export function moveUsingSystem(graph,providerID,useID,direction) {
  const uses=usingSystems(graph,providerID),index=uses.findIndex(use=>use.id===useID),next=index+direction;
  if(index<0||next<0||next>=uses.length)return false;
  [uses[index],uses[next]]=[uses[next],uses[index]];setUsingOrder(uses);return true;
}

export function entityIssues(graph,collection,record) {
  const issues={};
  const required=(key,label)=>{if(!String(record[key]??'').trim())issues[key]=`${label}: заполните поле.`;};
  if(['categories','resources','people','groups','roles','replacement_templates','layouts','policies','common_stages'].includes(collection))required('name','Название');
  if(collection==='resources') {
    if(!(graph.categories||[]).some(category=>category.id===record.category_id))issues.category_id='Выберите категорию.';
    const parent=validateRelation(graph,'parent',{resource_id:record.id,parent_id:record.parent_id});
    if(parent)issues.parent_id=parent;
    const category=(graph.categories||[]).find(category=>category.id===record.category_id);
    if(graph.policy_semantics_version>=6){if(record.layout_id&&!graph.layouts?.some(l=>l.id===record.layout_id))issues.layout_id='Назначенная схема отсутствует.';for(const [access,layout] of Object.entries(record.access_layout_ids||{}))if(!category?.access_types?.some(a=>a.id===access)||!graph.layouts?.some(l=>l.id===layout))issues['access-layout:'+access]='Исправьте назначение схемы для вида доступа.';}
    for(const a of category?.attributes||[])if(a.restrict_values&&Object.hasOwn(record.attributes||{},a.id)&&!a.values?.some(v=>v.id===record.attributes[a.id]))issues['attribute:'+a.id]='Выберите значение из списка. Прежнее значение сохранено для исправления.';
    for(const attribute of category?.attributes||[])if(Object.hasOwn(record.attributes||{},attribute.id)&&attribute.kind==='integer'&&!Number.isSafeInteger(record.attributes[attribute.id]))issues['attribute:'+attribute.id]='Введите целое число от −9 007 199 254 740 991 до 9 007 199 254 740 991.';
  }
  if(['memberships','assignments','uses','replacements'].includes(collection)) {
    const issue=validateRelation(graph,collection,record,record.id);
    if(issue)issues.relation=issue;
  }
  for(const [index,task] of (record.tasks||[]).entries()) {
    if(!(graph.roles||[]).some(role=>role.id===task.role_id))issues['task-role:'+index]=`Задача ${index+1}: выберите роль согласующих.`;
    const kind=task.source==='reverse_uses'?'reverse_uses_sequence':'parallel';
    const common=(graph.common_stages||[]).some(position=>position.id===task.position&&position.kind===kind);
    const mixed=graph.policy_semantics_version>=5&&task.source==='target'&&common;
    if(!(record.protected?common:mixed||(graph.layouts||[]).some(layout=>layout.positions?.some(position=>position.id===task.position&&position.kind===kind))))issues['task-position:'+index]=`Задача ${index+1}: выберите совместимую позицию в схеме.`;
  }
  Object.assign(issues,conditionIssues(graph,record));
  if(collection==='common_stages'){
    if(!['before_local','after_local'].includes(record.phase))issues.phase='Выберите часть общего маршрута.';
    if(!['parallel','reverse_uses_sequence'].includes(record.kind))issues.kind='Выберите тип общего этапа.';
  }
  if(collection==='layouts'&&!record.positions?.length&&!(graph.policy_semantics_version>=4&&graph.common_stages?.length))issues.positions='Добавьте этап или настройте общие обязательные этапы.';
  if(collection==='policies'){
    Object.assign(issues,scopeIssues(graph,record.resource_scope));
    if(record.protected&&(!record.tasks?.length||record.exclude_task_ids?.length))issues.protected='Защищённая политика должна содержать общие задачи и не должна исключать другие задачи.';
    if(protectedExclusions(graph,record).length&&(!record.exception_reason?.trim()||!record.resource_scope&&!record.conditions?.some(c=>['resource_eq','category_eq'].includes(c.kind))))issues.exception_reason='Исключение защищённой задачи требует причины и ресурсной области.';
  }
  if(collection==='categories')for(const a of record.attributes||[])if(a.restrict_values&&(a.kind!=='string'||!a.values?.length))issues['dictionary:'+a.id]='Для выбора из списка добавьте хотя бы один вариант текстового атрибута.';
  if(collection==='categories')for(const attribute of record.attributes||[])for(const [index,value] of (attribute.values||[]).entries())if((!value.id||value.id!==value.id.trim())||!value.name?.trim()||attribute.values.filter(v=>v.id===value.id).length>1)issues['dictionary:'+attribute.id+':'+index]='Значение справочника: укажите уникальный код и название.';
  if(collection==='categories')for(const key of ['access_types','attributes'])for(const [index,item] of (record[key]||[]).entries())if(!String(item.name??'').trim())issues[key+':'+index]='Заполните название '+(key==='attributes'?'атрибута.':'вида доступа.');
  return issues;
}
export function graphIssues(graph) {
  const issues=[];for(const value of graph.purpose_values||[])if((!value.id||value.id!==value.id.trim())||!value.name?.trim()||graph.purpose_values.filter(v=>v.id===value.id).length>1)issues.push({collection:'categories',id:graph.categories?.[0]?.id||'',field:'purpose_values',message:'Справочник целей: укажите уникальные коды и названия.'});
  for(const collection of [...CATALOG_PAGES,...RULE_PAGES].filter(page=>page!=='graph'))
    for(const record of graph[collection]||[])for(const [field,message] of Object.entries(entityIssues(graph,collection,record)))issues.push({collection,id:record.id,field,message});
  return issues;
}
