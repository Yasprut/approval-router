import {bulkAssignmentPlan,applyBulkAssignments} from './operator-model.js';
import {resourcePath} from './graph-model.js';
const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n;};
export function openBulkAssignments({getGraph,identity,onCommit,makeID}){
 const origin=identity(),dialog=node('dialog','','confirmation bulk-assignments');dialog.setAttribute('aria-label','Массовое назначение роли');
 dialog.append(node('h2','Назначить роль нескольким ресурсам'),node('p','Добавляются только явные назначения в текущий черновик. Уже существующие связи сохраняются. Для рабочего применения нужны сохранение, проверка и публикация.','hint'));
 let roleID='',kind='person',subjectID='',plan=null;const selected=new Set();
 const error=node('p','','field-error');error.setAttribute('role','alert');const preview=node('div','','bulk-preview');
 const invalidate=()=>{plan=null;preview.replaceChildren();apply.disabled=true;error.textContent='';};
 function choice(label,options,change){const wrap=node('label',label,'field'),input=node('select');input.setAttribute('aria-label',label);input.add(new Option('— выберите —',''));for(const o of options)input.add(new Option(o.name,o.id));input.onchange=()=>{change(input.value);invalidate();};wrap.append(input);dialog.append(wrap);return input;}
 const g=getGraph();choice('Роль для массового назначения',g.roles||[],v=>roleID=v);
 const subject=()=>getGraph()[kind==='group'?'groups':'people']||[];let who;
 choice('Кого назначить на ресурсы',[{id:'person',name:'Человека'},{id:'group',name:'Группу'}],v=>{kind=v;subjectID='';who.replaceChildren(new Option('— выберите —',''));for(const o of subject())who.add(new Option(o.name,o.id));}).value='person';
 who=choice('Человек или группа для массового назначения',subject(),v=>subjectID=v);
 const search=node('input');search.type='search';search.setAttribute('aria-label','Поиск ресурсов для массового назначения');search.placeholder='Название, путь или ID';dialog.append(search);
 const count=node('p','','hint'),list=node('div','','bulk-resource-list');dialog.append(count,list);
 function draw(){list.replaceChildren();count.textContent=`Выбрано ${selected.size} из 200. Выбор сохраняется при поиске.`;
  for(const r of getGraph().resources||[]){const label=resourcePath(getGraph(),r.id);if(!`${label} ${r.id}`.toLocaleLowerCase('ru').includes(search.value.toLocaleLowerCase('ru')))continue;
   const wrap=node('label',label,'check'),input=node('input');input.type='checkbox';input.checked=selected.has(r.id);input.setAttribute('aria-label','Выбрать ресурс: '+r.name);input.onchange=()=>{if(input.checked&&selected.size>=200){input.checked=false;error.textContent='Максимум 200 ресурсов за операцию.';return;}input.checked?selected.add(r.id):selected.delete(r.id);invalidate();count.textContent=`Выбрано ${selected.size} из 200. Выбор сохраняется при поиске.`;};wrap.prepend(input);list.append(wrap);
  }
 }
 search.oninput=draw;draw();
 const actions=node('div','','row');const inspect=node('button','Предварительный просмотр назначений','action secondary');
 inspect.onclick=()=>{try{if(identity()!==origin)throw new Error('Выбран другой черновик. Откройте операцию заново.');plan=bulkAssignmentPlan(getGraph(),[...selected],roleID,kind,subjectID);preview.replaceChildren(node('h3',`Добавится: ${plan.added.length}. Уже существует: ${plan.existing.length}.`));
  if(plan.empty_group)preview.append(node('p','Группа пуста. Назначение не обеспечит согласующих до добавления участников.','order-warning'));
  for(const id of plan.added)preview.append(node('p','Добавить: '+resourcePath(getGraph(),id)));for(const id of plan.existing)preview.append(node('p','Уже есть: '+resourcePath(getGraph(),id)));apply.disabled=!plan.added.length;error.textContent='';
 }catch(e){error.textContent=e.message;apply.disabled=true;}};
 const apply=node('button','Добавить назначения в черновик','action');apply.disabled=true;apply.onclick=()=>{try{if(identity()!==origin)throw new Error('Выбран другой черновик.');const count=applyBulkAssignments(getGraph(),plan,()=>makeID('assignment'));dialog.close();onCommit(count);}catch(e){error.textContent=e.message;apply.disabled=true;}};
 const cancel=node('button','Отмена','action secondary');cancel.onclick=()=>dialog.close();actions.append(inspect,apply,cancel);dialog.append(error,preview,actions);dialog.addEventListener('close',()=>dialog.remove(),{once:true});document.body.append(dialog);dialog.showModal();
}
