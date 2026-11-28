import {canChooseRole,roleState} from './role-model.js';
const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n;};
const labels={all:'Есть на всех',partial:'Есть на части',none:'Нигде не назначена',unknown:'Проверка не завершена',no_area:'Сейчас нет подходящих ресурсов'};
let pickerNumber=0;
const named=(graph,key,id)=>graph[key]?.find(x=>x.id===id)?.name||id;

// Updates this picker in place: delayed research must not rebuild the editor,
// move the caret, change task fields or steal keyboard focus.
export function mountRolePicker(parent,{getGraph,getPolicy,getSource,getValue,onChange,research,label='Роль согласующих',onFix=()=>{},allowFix=true}){
 const host=node('div','','role-picker');parent.append(host);
 const wrap=node('label',label,'field'),select=node('select');select.setAttribute('aria-label',label);select.disabled=true;select.add(new Option('— проверка назначений —',''));if(getValue())select.add(new Option('Ранее выбранная роль · '+named(getGraph(),'roles',getValue()),getValue(),true,true));select.dataset.focusKey=label+':'+(getPolicy().id||'recipe')+':'+(parent.closest('[data-task-id]')?.dataset.taskId||'recipe');wrap.append(select);host.append(wrap);
 const feedback=node('p','','hint');feedback.id='role-feedback-'+(++pickerNumber);select.setAttribute('aria-describedby',feedback.id);feedback.setAttribute('role','status');host.append(feedback);
 const search=node('input');search.type='search';search.setAttribute('aria-label','Поиск: '+label);search.placeholder='Поиск роли';host.insertBefore(search,wrap);
 const refresh=node('button','Проверить назначения ролей','action secondary');host.append(refresh);
 const evidence=node('details');evidence.append(node('summary','Кто назначен и где есть пробелы'));const details=node('div');evidence.append(details);host.append(evidence);
 let alive=true,currentToken=0,report=null,inspectedRole='',timer=null;
 const currentKey=()=>JSON.stringify({policy:getPolicy().conditions,scope:getPolicy().resource_scope,source:getSource()});
 function draw(){
  if(!alive||!host.isConnected)return;
  const graph=getGraph(),value=getValue(),entry=research.peek(getPolicy(),getSource());report=entry?.report||null;
  const previousFocus=document.activeElement===select;
const inspectionFocused=document.activeElement?.getAttribute('aria-label')==='Просмотреть назначения роли';
  select.replaceChildren(new Option('— выберите —',''));
  const groups=new Map(),query=search.value.toLocaleLowerCase('ru');
  for(const role of graph.roles||[]){
   if(query&&!role.name.toLocaleLowerCase('ru').includes(query)&&!role.id.toLocaleLowerCase('ru').includes(query)&&role.id!==value)continue;
   const state=roleState(report,role.id);if(report?.exact_resource_id&&!canChooseRole(report,role.id)&&role.id!==value)continue;let text=role.name;
   const coverage=report?.roles.find(x=>x.id===role.id);
   if(coverage&&report?.complete&&report.target_count)text+=` — ${coverage.covered_targets} из ${report.target_count}`;
   if(report?.exact_resource_id&&coverage?.details.length===1&&coverage.details[0].people_count)text+=' · '+coverage.details[0].people_ids.slice(0,3).map(id=>named(graph,'people',id)).join(', ');
   const groupLabel=report?.exact_resource_id&&(state==='none'||state==='partial')?'Недоступные роли':labels[state];
   if(!groups.has(groupLabel)){const group=node('optgroup');group.label=groupLabel;groups.set(groupLabel,group);select.append(group);}
   const option=new Option(text,role.id);option.disabled=report? !canChooseRole(report,role.id):true;groups.get(groupLabel).append(option);
  }
  const order=[labels.all,labels.partial,labels.no_area,labels.unknown,labels.none,'Недоступные роли'];for(const [title,group] of [...groups].sort((a,b)=>order.indexOf(a[0])-order.indexOf(b[0])))select.append(group);
  if(value&&![...select.options].some(o=>o.value===value))select.add(new Option('Ранее выбранная роль · '+named(graph,'roles',value),value));
  select.value=value||'';select.disabled=entry?.pending||!report;
  if(previousFocus)select.focus({preventScroll:true});
  const inspected=inspectedRole||value;const state=roleState(report,value),strictInvalid=!!value&&!!report?.exact_resource_id&&state!=='all';select.setAttribute('aria-invalid',String(strictInvalid));
  feedback.className=strictInvalid?'field-error':'hint';
  feedback.textContent=entry?.pending?'Проверяем область и исходные назначения…':entry?.error?'Назначения не проверены: '+entry.error:!report?'Назначения ещё не проверены.':!report.complete?'Исследование неполное. Точные итоговые счётчики не установлены.':!report.target_count?'Сейчас нет подходящих ресурсов. Это не подтверждение покрытия будущего каталога.':`Назначения на целевых ресурсах: ${report.target_count}. ${report.source==='reverse_uses'?`Пар с использующими системами: ${report.binding_count}. `:''}${value?labels[state]+'. ':''}Доступность людей и итоговый маршрут проверяются отдельно.`;
  details.replaceChildren();
  if(!report)return;
  if(report.no_using_targets?.length)for(const id of report.no_using_targets)problem('Нет использующих систем',id,'resources',id);
  for(const id of report.unordered_targets||[])problem('Не задан полный порядок использующих систем',id,'resources',id);
  const preview=node('label','Просмотреть назначения роли','field'),inspect=node('select');inspect.setAttribute('aria-label','Просмотреть назначения роли');inspect.add(new Option('— выберите роль для просмотра —',''));
  for(const role of graph.roles||[]){if(query&&!role.name.toLocaleLowerCase('ru').includes(query)&&role.id!==inspected)continue;inspect.add(new Option(`${role.name} · ${labels[roleState(report,role.id)]}`,role.id));}
  inspect.value=inspected||'';inspect.onchange=()=>{inspectedRole=inspect.value;evidence.open=true;draw();};preview.append(inspect);details.append(preview);if(inspectionFocused)inspect.focus({preventScroll:true});
  const coverage=report.roles.find(x=>x.id===inspected);if(inspected)details.append(node('h4',named(graph,'roles',inspected)));
  if(coverage)for(const binding of coverage.details){
   const row=node('div','','role-binding');row.dataset.roleBinding=binding.resource_id;
   row.append(node('strong',`${named(graph,'resources',binding.target_id)}${binding.target_id!==binding.resource_id?' → '+named(graph,'resources',binding.resource_id):''}`));
   row.append(node('p',binding.people_count?`Исходных людей: ${binding.people_count}. ${binding.people_ids.map(id=>named(graph,'people',id)).join(', ')}`:binding.code==='empty_group'?'Назначены только пустые группы.':'Нет назначения этой роли.'));
   if(binding.group_ids.length)row.append(node('p','Назначенные группы: '+binding.group_ids.map(id=>named(graph,'groups',id)).join(', ')));
   if(!binding.people_count)fix(row,'Назначить согласующих: '+named(graph,'resources',binding.resource_id),'resources',binding.resource_id,inspected);
   for(const id of binding.empty_group_ids){row.append(node('p','Пустая группа: '+named(graph,'groups',id),'order-warning'));fix(row,'Пополнить группу: '+named(graph,'groups',id),'groups',id,inspected);}
   if(!binding.details_complete)row.append(node('p','Показана часть людей/групп; число исходных людей полное.','hint'));
   details.append(row);
  }
  if(report.details_complete===false)details.append(node('p','Подробности ограничены; счётчики полные только при полной проверке области.','hint'));
  if(value&&state==='none'&&!coverage?.details.length)details.append(node('p','Роль не назначена в исследованной части. Откройте ресурс для настройки назначений.'));
 }
 function fix(row,text,collection,id,roleID){if(!allowFix)return;const action=node('button',text,'action secondary');action.onclick=()=>onFix(collection,id,roleID);row.append(action);}
 function problem(text,target,collection,id){const row=node('div','','order-warning');row.append(node('p',text+' · '+named(getGraph(),'resources',target)));fix(row,'Исправить: '+named(getGraph(),collection,id),collection,id,getValue());details.append(row);}
 async function load(explicit=false){
  const token=++currentToken,area=currentKey();
  const promise=research.load(getPolicy(),getSource(),{refresh:explicit});draw();
  try{await promise;}catch{};
  if(alive&&host.isConnected&&token===currentToken&&area===currentKey())draw();
 }
 search.oninput=draw;refresh.onclick=()=>load(true);
 select.onchange=()=>{
  const next=select.value;
  // Checking the live cache also rejects stale/programmatic selections.
  const live=research.peek(getPolicy(),getSource())?.report;
  if(next&&(!live||!canChooseRole(live,next))){select.value=getValue()||'';feedback.textContent='Выберите роль с исходными назначениями или исправьте назначения.';return;}
  inspectedRole='';onChange(next);draw();
 };
 draw();load();
 return {sync(){draw();if(!research.peek(getPolicy(),getSource())){clearTimeout(timer);timer=setTimeout(()=>load(),650);}},refresh(){return load();},dispose(){alive=false;currentToken++;clearTimeout(timer);},canCommit(){const r=research.peek(getPolicy(),getSource())?.report;return !!getValue()&&!!r&&canChooseRole(r,getValue());},element:host};
}
