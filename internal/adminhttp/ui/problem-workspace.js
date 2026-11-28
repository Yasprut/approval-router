import {problemLabels,problemsFingerprint} from './operator-model.js';
import {resourcePath} from './graph-model.js';
const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n;};
export function mountProblemWorkspace(parent,{state,getGraph,getBefore,identity,send,onEdit,onTest}){
 const box=node('section','','card approval-problems');box.append(node('h2','Проблемы согласования'),node('p','Исходные назначения проверяются для задач правил. Сравнение с сохранённой ревизией показывает последствия ваших локальных изменений. Отпуск, замены и исключения задач проверяйте на конкретной заявке.','hint'));
 const status=node('p');status.setAttribute('role','status');status.dataset.problemStatus='';box.append(status);
 const search=node('input');search.type='search';search.setAttribute('aria-label','Поиск проблем согласования');search.placeholder='Ресурс, правило, роль или причина';search.value=state.problemSearch||'';box.append(search);
 const content=node('div');let shown=50;const name=(kind,id)=>getGraph()[kind]?.find(x=>x.id===id)?.name||getBefore()[kind]?.find(x=>x.id===id)?.name||id||'';
 const key=p=>JSON.stringify(p);
 function draw(){
  const entry=state.problemReport,fresh=entry?.fingerprint===problemsFingerprint(getGraph(),getBefore());content.replaceChildren();
  status.textContent=entry?.pending?'Проверяем назначения и последствия изменений…':!entry?'Обзор ещё не выполнен.':!fresh?'Граф изменился. Обновите обзор: прежние предупреждения не описывают текущие назначения.':entry.error?'Не удалось проверить: '+entry.error:`Предупреждений: ${entry.report.current.issues.length}. Проверено источников: ${entry.report.current.sources} из ${entry.report.current.total_sources}.${entry.report.current.complete?'':' Обзор неполный; остальные проблемы не установлены.'}`;
  if(!fresh||!entry?.report||entry.pending)return;const report=entry.report,added=new Set(report.added.map(key));
  content.append(node('p',report.comparison_complete?`По сравнению с сохранённой ревизией: новых предупреждений ${report.added.length}, устранено ${report.resolved.length}.`:'Сравнение неполное: новые и устранённые проблемы не объявляются.','hint'));
  const text=p=>[name('policies',p.policy_id),name('roles',p.role_id),p.target_id?'Заявка на '+name('resources',p.target_id):'',p.resource_id&&p.resource_id!==p.target_id?'Согласуют на '+name('resources',p.resource_id):'',p.group_id?'Группа: '+name('groups',p.group_id):'',problemLabels[p.code]||p.code].filter(Boolean).join(' · ');
  const items=report.current.issues.filter(p=>text(p).toLocaleLowerCase('ru').includes(search.value.toLocaleLowerCase('ru')));
  content.append(node('p',`Найдено ${items.length}; показано ${Math.min(shown,items.length)}.`,'hint'));
  if(!items.length)content.append(node('p',report.current.complete?'В проверенной области предупреждений не найдено.':'В просмотренной части предупреждений не найдено. Оставшаяся область не проверена.'));
  for(const p of items.slice(0,shown)){
   const row=node('div','','subcard problem-row');row.dataset.problemCode=p.code;row.append(node('strong',(added.has(key(p))?'Новое · ':'')+(problemLabels[p.code]||p.code)),node('p',text(p)));
   if(p.resource_id&&p.target_id!==p.resource_id)row.append(node('p','Согласующие нужны на использующей системе; назначение на целевой базе её не покрывает.','hint'));
   const actions=node('div','','row');
   if(p.policy_id)actions.append(action('Открыть правило: '+name('policies',p.policy_id),()=>onEdit('policies',p.policy_id,p)));
   if(p.resource_id&&getGraph().resources.some(r=>r.id===p.resource_id))actions.append(action('Исправить ресурс: '+name('resources',p.resource_id),()=>onEdit('resources',p.resource_id,p)));
   if(p.group_id&&getGraph().groups.some(g=>g.id===p.group_id))actions.append(action('Пополнить группу: '+name('groups',p.group_id),()=>onEdit('groups',p.group_id,p)));
   if(p.target_id&&getGraph().resources.some(r=>r.id===p.target_id&&r.requestable))actions.append(action('Проверить заявку: '+name('resources',p.target_id),()=>onTest(p.target_id)));
   row.append(actions);content.append(row);
  }
  if(shown<items.length)content.append(action('Показать ещё 50 предупреждений',()=>{shown+=50;draw();}));
  if(report.resolved.length){const resolved=node('details');resolved.append(node('summary','Устранённые предупреждения: '+report.resolved.length));for(const p of report.resolved)resolved.append(node('p',text(p)));content.append(resolved);}
 }
 function action(label,fn){const b=node('button',label,'action secondary');b.onclick=fn;return b;}
 const refresh=action('Обновить проблемы и последствия',async()=>{
  const fingerprint=problemsFingerprint(getGraph(),getBefore()),origin=identity(),entry={fingerprint,pending:true,report:null,error:''};state.problemReport=entry;draw();refresh.disabled=true;
  try{const report=await send('/admin/approval-problems','POST',{graph:structuredClone(getGraph()),before:structuredClone(getBefore())});if(identity()!==origin||state.problemReport!==entry||fingerprint!==problemsFingerprint(getGraph(),getBefore()))return;entry.report=report;}
  catch(e){if(identity()===origin&&state.problemReport===entry)entry.error=e.message;}
  finally{entry.pending=false;refresh.disabled=false;if(box.isConnected)draw();}
 });search.oninput=()=>{state.problemSearch=search.value;shown=50;draw();};box.append(refresh,content);parent.append(box);draw();return {sync:draw};
}
