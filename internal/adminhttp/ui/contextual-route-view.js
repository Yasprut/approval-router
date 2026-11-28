import {assignedLayout} from './authoring-context.js';
import {resourceChoices} from './policy-context.js';
import {contextualSequence} from './contextual-route-model.js';
import {conditionText,configuredTaskLabel} from './route-model.js';
import {scopeSummary} from './resource-scope.js';
import {availableAccessTypes} from './form-state.js';
import {commonPhases,protectedLabel} from './common-requirements.js';

// A shared view for both editors. The caller owns draft mutations and the
// existing exact calculator; this component renders server research only.
export function mountContextualRoute(parent,options){
 const {graph:g,owner,kind,view,snapshot,el,button,field,select,esc,onViewChange,refresh,openPolicy,editPosition,addPosition,addTask,renderCalculation}=options;
 const box=el('section','','contextual-route');box.setAttribute('aria-label','Последовательность согласования');
 box.append(el('h3','Последовательность согласования'));const help=el('a','Как настроить Redis и проверить маршрут');help.href='/contextual-route-guide.html';help.target='_blank';box.append(help);
 box.append(el('p','Условия редактируемого правила определяют просмотр. Защита, область политики и размещение задачи показываются отдельно.','hint'));
 const controls=el('div','','row route-view-modes');
 for(const [mode,label] of [['possible','Возможная последовательность'],['exact','Маршрут конкретной заявки']]){
  const control=button(label,()=>onViewChange({mode}));control.setAttribute('aria-pressed',String((view.mode||'possible')===mode));controls.append(control);
 }
 box.append(controls);
 parent.append(box);
 if(view.mode==='exact'){renderCalculation(box);return;}
 const resourceCondition=owner.conditions?.find(c=>c.kind==='resource_eq')?.value;
 const resourceID=resourceCondition||view.resource||'';
 const viewingResources=resourceChoices(g,owner).filter(r=>r.requestable&&(g.policy_semantics_version<6||kind!=='layouts'||r.layout_id===owner.id||Object.values(r.access_layout_ids||{}).includes(owner.id)));
 if(g.policy_semantics_version>=6&&resourceID){const layoutID=view.access?assignedLayout(g,resourceID,view.access):g.resources.find(r=>r.id===resourceID)?.layout_id;box.append(el('p','Назначенная схема: '+esc(g.layouts.find(l=>l.id===layoutID)?.name||'не назначена / зависит от вида доступа'),'assigned-layout-caption'));}
 if(!resourceCondition){
  box.append(el('p','Широкая область может давать разные маршруты. Ресурс и доступ ниже только сужают просмотр; сохранённые условия не меняются.','hint'));
  select(box,'Ресурс просмотра',view.resource||'',viewingResources,value=>onViewChange({resource:value,access:''}),{empty:true,draft:false});
 }else box.append(el('p',`Ресурс из условий: ${esc(g.resources?.find(r=>r.id===resourceID)?.name||resourceID)}`,'hint'));
 const accesses=resourceID?availableAccessTypes(g,resourceID):[...new Map(viewingResources.flatMap(r=>availableAccessTypes(g,r.id)).map(a=>[a.id,a])).values()];
 select(box,'Доступ просмотра',view.access||'',accesses,value=>onViewChange({access:value}),{empty:true,draft:false});
 box.append(button('Обновить последовательность',refresh));
 const pending=snapshot.pending,result=snapshot.result;
 const status=el('p',pending?'Исследуем совместные условия…':snapshot.error?esc(snapshot.error):result?`Исследовано ${result.inspected_scenarios} заявок${result.complete?' · поиск полный':' · поиск неполный: неизвестные задачи сохранены'}.`:'Применимость пока не установлена.','route-research-status');status.setAttribute('role','status');box.append(status);
 box.append(el('p','Найденный пример доказывает возможное добавление задачи. Реальные исключения, выбранную схему и доступных кандидатов определит расчёт конкретной заявки.','hint'));
 let layouts=g.layouts||[];
 if(kind==='layouts')layouts=[owner];
 else layouts=result?layouts.filter(l=>result.layouts.some(x=>x.layout_id===l.id&&x.status==='compatible')):[];
 const selected=layouts.find(l=>l.id===view.layoutID)||layouts[0];
 if(kind==='policies'&&layouts.length)select(box,'Просмотреть совместимую схему',selected.id,layouts,value=>onViewChange({layoutID:value}),{draft:false});
 if(!selected){box.append(el('p',result?'Для области политики не найден назначенный порядок. Проверьте назначения схем в карточках ресурсов.':'Список схем появится после исследования области.','order-warning'));return;}
 if(kind==='policies'&&g.policy_semantics_version<6)box.append(el('p',`Условия схемы: ${esc((selected.conditions||[]).map(c=>conditionText(c,g)).join(' И ')||'Все допустимые заявки')}`,'hint'));
 const model=contextualSequence(g,selected,result,resourceID);
 if(model.layout?.problem)box.append(el('p',esc(model.layout.problem),'order-warning'));
 if(!result){
  box.append(el('p','Задачи появятся после исследования выбранной области.','order-warning'));
  // The local editable positions remain available even before research ends.
  model.stages=model.stages.filter(s=>!s.position.common).map(s=>({...s,tasks:[]}));
 }
 const timeline=el('div','','combined-scheme contextual-sequence');
 let serial=0;
 for(const stage of model.stages){
  const row=el('section','','scheme-stage');row.dataset.positionId=stage.position.id;
  row.append(el('h4',`Этап ${++serial} · ${esc(stage.position.name||'Согласование')}`));
  if(stage.position.common)row.append(el('p',esc(commonPhases.find(p=>p.id===stage.position.phase)?.name||'Общая позиция'),'common-placement-caption'));
  row.append(el('p',stage.position.kind==='parallel'?'Задачи параллельны. Следующий этап начинается после завершения всех задач.':stage.approvalResourceID?`Согласуют по ресурсу ${esc(g.resources.find(r=>r.id===stage.approvalResourceID)?.name||stage.approvalResourceID)}. Далее — следующая система по заданному порядку.`:'Последовательность использующих ресурсов по явному порядку.','hint'));
  if(stage.problem)row.append(el('p',esc(stage.problem),'order-warning'));
  if(kind==='layouts'&&!stage.position.common)editPosition(row,stage.position,selected);
  if(kind==='layouts'&&addTask&&(!stage.position.common||stage.position.kind==='parallel'))row.append(button('Добавить задачу в этот этап',()=>addTask(stage.position)));
  for(const item of stage.tasks)renderTask(row,item,stage.approvalResourceID||resourceID);
  if(!stage.tasks.length)row.append(el('p','Редактируемый локальный этап. В точном маршруте пустое место пропускается.','hint'));
  timeline.append(row);
 }
 if(!model.stages.length)timeline.append(el('p','В этом контексте нет потенциальных задач с местом в последовательности.','hint'));
 box.append(timeline);
 if(kind==='layouts')box.append(button('Добавить этап',addPosition));
 if(result&&(model.unknown.length||model.unplaced.length)){
  const diagnostics=el('section','','route-context-diagnostics');diagnostics.append(el('h4','Требует уточнения'));
  if(model.unknown.length){
   diagnostics.append(el('p',`Неопределённых задач: ${model.unknown.length}. Условия некорректны или исследование неполное; применимость не исключена.`));
   const unknown=el('details','<summary>Уточнить неопределённые задачи</summary>');
   for(const item of model.unknown)unknown.append(button(configuredTaskLabel(item.policy,item.task,g),()=>openPolicy(item.policy.id)),el('p',esc(item.compatibility.problem||snapshot.error||'Для этой задачи нет доказательства совместимости или несовместимости.')));
   diagnostics.append(unknown);
  }
  for(const item of model.unplaced){diagnostics.append(el('p','Нет места в этой схеме: '+esc(configuredTaskLabel(item.policy,item.task,g))));diagnostics.append(button('Исправить размещение: '+item.policy.name,()=>openPolicy(item.policy.id)));}
  box.append(diagnostics);
 }
 if(result&&model.exceptions.length){const exceptions=el('details','<summary>Потенциальные явные исключения</summary>');for(const policy of model.exceptions)exceptions.append(button(policy.name,()=>openPolicy(policy.id)),el('p',esc(policy.exception_reason||'Исключение обычной задачи при совместном выполнении условий')));box.append(exceptions);}
 const technical=el('details','<summary>Данные исследования</summary>');technical.append(el('p',`Отпечаток входов: ${esc(result?.input_fingerprint||'не проверен')}. Лимит ${result?.scenario_limit||2048} заявок. ${g.policy_semantics_version>=6?'Схема определяется назначением ресурса и вида доступа.':'Совпадение условий схемы не означает её выбор: явные замены учитываются только при расчёте.'}`));box.append(technical);

 function renderTask(parent,item,approvalID){
  const {policy,task,compatibility}=item,card=el('article','','scheme-task');card.dataset.policyId=policy.id;
  if(policy.protected)card.classList.add('protected-common');
  card.append(el('span',policy.protected?protectedLabel:'Обычная политика',policy.protected?'protected-badge':'badge neutral'));
  card.append(button(policy.name,()=>openPolicy(policy.id)));
  card.append(el('p',`Роль: ${esc(g.roles?.find(r=>r.id===task.role_id)?.name||'не выбрана')} · ${task.mode==='all'?'Нужны все согласия':'Достаточно одного согласия'}`));
  const resourceLabel=approvalID?g.resources?.find(r=>r.id===approvalID)?.name||approvalID:'';
  card.append(el('p',`Источник: ${task.source==='reverse_uses'?'использующая система':'целевой ресурс'}${resourceLabel?' · '+esc(resourceLabel):''}`,'hint'));
  const scope=[policy.resource_scope?scopeSummary(g,policy.resource_scope):'',...(policy.conditions||[]).filter(c=>['resource_eq','category_eq'].includes(c.kind)).map(c=>conditionText(c,g))].filter(Boolean).join(' И ')||'Все ресурсы';
  card.append(el('p','Область: '+esc(scope),'hint'));
  const conditions=(policy.conditions||[]).filter(c=>!['resource_eq','category_eq'].includes(c.kind));
  card.append(el('p','Добавится при: '+esc(conditions.map(c=>conditionText(c,g)).join(' И ')||'любой заявке в этой области'),'policy-conditions'));
  const evidence=el('details','<summary>Основания и пример</summary>');evidence.append(el('p','Условия: '+esc((policy.conditions||[]).map(c=>conditionText(c,g)).join(' И ')||'Все допустимые заявки')));
  if(compatibility.witness){const w=compatibility.witness;evidence.append(el('p',`Пример: ${esc(g.resources?.find(r=>r.id===w.resource_id)?.name||w.resource_id)} · ${esc(accesses.find(a=>a.id===w.access_type_id)?.name||w.access_type_id)} · срок ${w.duration_days??'не указан'} · цель ${esc(w.purpose||'не указана')}`));}
  evidence.append(el('p','Исследование условий не проверяет текущую доступность людей. Для готового маршрута рассчитайте конкретную заявку.','hint'));card.append(evidence);
  for(const warning of result?.assignment_warnings?.[policy.id]||[])if(warning.task_id===task.id&&(!approvalID||warning.resource_id===approvalID))card.append(el('p',esc(({'no_assignment':'Нет исходного назначения','empty_group':'Назначенная группа пуста','no_using_resources':'Нет использующих ресурсов'}[warning.code]||warning.code)+' · '+(g.resources.find(r=>r.id===warning.resource_id)?.name||warning.resource_id)),'order-warning'));
  parent.append(card);
 }
}
