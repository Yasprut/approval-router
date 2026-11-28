import {optionLabel} from './workspace-model.js';
import {conditionText,configuredTaskLabel} from './route-model.js';
import {impactRows,basisGraph,traceLabels} from './impact-model.js';
import {mountGraphWorkspace} from './graph-workspace.js';
const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n};
const button=(text,fn)=>{const b=node('button',text,'action secondary');b.type='button';b.onclick=fn;return b};
const changeLabels={mode:'Правило согласия',added:'Добавлена задача',removed:'Удалена задача',moved:'Порядок этапов',candidates:'Кандидаты',evidence:'Основания',name:'Переименование',layout:'Ряд',readiness:'Готовность',reasons:'Причины',availability:'Допустимость пары',initial:'Первая версия'};
const labels={ready:'Готов',unresolved:'Не разрешён',no_active_version:'Нет активной версии',resource_removed:'Нет ресурса',access_unavailable:'Доступ недоступен',not_requestable:'Ресурс не запрашивается',requester_unavailable:'Нет заявителя',technical_failure:'Технический сбой'};
export function mountImpactWorkspace(parent,{state,prepared,draft,dirty,api,send,renderRoute,renderDiagnostics,diffView,onIDChange,onEdit,scoped=false}){
 const root=node('section','','card impact-workspace');root.append(node('h2','Что изменится после публикации'));root.append(node('p','Сравниваем действующую опубликованную версию и этот подготовленный кандидат. Смена черновика не обновляет сохранённый отчёт: его нужно рассчитать заново.','hint'));root.append(node('p','Исследование подбирает проверочные заявки и показывает разницу маршрутов. Оно не доказывает все возможные случаи и не заменяет обязательную проверку PR.','hint'));parent.append(root);
 const versions=node('p',`После: подготовленный кандидат ${prepared?.version_id||'не выбран'} · ревизия ${prepared?.source?.draft_revision||draft?.revision||'не указана'}`,'source-label');root.append(versions);
 const baseline=node('p','До: читаем опубликованную версию…','source-label');root.append(baseline);
 api('/admin/active').then(data=>{if(baseline.isConnected)baseline.textContent='До: опубликованная версия '+(data.active?.version_id||'отсутствует');}).catch(e=>{if(baseline.isConnected)baseline.textContent='Основа не прочитана: '+e.message;});
 let disposed=false,graphs=[],controller=null;
 const controls=node('div','','request-fields');root.append(controls);
 const field=(label,input)=>{const l=node('label',label,'field');l.append(input);controls.append(l);return input};
 const requester=field('Заявитель анализа',node('select'));
 for(const p of prepared?.graph?.people||[])requester.add(new Option(p.name,p.id));requester.value=state.requesterID||prepared?.graph?.people?.find(p=>p.id==='requester')?.id||prepared?.graph?.people?.[0]?.id||'';state.requesterID=requester.value;requester.onchange=()=>state.requesterID=requester.value;
 state.maxScenarios||=2048;
 const max=field('Лимит сценариев анализа',node('input'));max.type='number';max.min=1;max.max=2048;max.value=state.maxScenarios||2048;max.oninput=()=>state.maxScenarios=Number(max.value);
 const focus=field('Область анализа',node('select'));focus.add(new Option(scoped?'Все доступные ресурсы':'Весь каталог',''));for(const r of prepared?.graph?.resources||[])if(r.requestable)focus.add(new Option(optionLabel(prepared.graph,'resources',r),r.id));focus.value=state.focusResourceID||'';focus.onchange=()=>state.focusResourceID=focus.value;
 const virtual=field('Виртуальное отсутствие (не записывается)',node('select'));virtual.multiple=true;
 for(const p of prepared?.graph?.people||[])virtual.add(new Option(p.name,p.id,false,state.virtualIDs?.includes(p.id)));virtual.onchange=()=>state.virtualIDs=[...virtual.selectedOptions].map(o=>o.value);
 const feedback=node('p','','impact-status');feedback.setAttribute('role','status');root.append(feedback);
 const actions=node('div','','row');root.append(actions);
 const start=button('Сравнить опубликованную версию и кандидат',analyze);start.disabled=!prepared;actions.append(start);
 const cancel=button('Отменить анализ',()=>controller?.abort());cancel.disabled=true;actions.append(cancel);
 const reload=button('Проверить актуальность отчёта',refresh);reload.disabled=!state.reportID;actions.append(reload);
 const reportID=field('ID сохранённого анализа',node('input'));reportID.value=state.reportID||'';
 actions.append(button('Открыть сохранённый анализ',async()=>{state.reportID=reportID.value.trim();state.selected='';onIDChange(state.reportID);await refresh()}));
 const output=node('div');root.append(output);
 const clearGraphs=()=>{for(const graph of graphs)graph.destroy();graphs=[]};
 const stale=()=>!state.report||state.report.stale_reasons?.length||dirty||state.report.candidate_version_id!==prepared?.version_id||(draft?.id===state.report.draft_id&&draft.revision!==state.report.draft_revision);
 async function refresh(){
  if(!state.reportID)return;feedback.textContent='Чтение сохранённого анализа…';
  try{const report=await api('/admin/impacts/'+encodeURIComponent(state.reportID));if(disposed)return;state.report=report;
   const [after,before]=await Promise.all([api('/admin/versions/'+encodeURIComponent(report.candidate_version_id)),report.base_version_id?api('/admin/versions/'+encodeURIComponent(report.base_version_id)):Promise.resolve(null)]);if(disposed)return;
   state.afterGraph=after.graph;state.beforeGraph=before?.graph;reportID.value=report.id;reload.disabled=false;feedback.textContent='';show();
  }catch(err){if(!disposed){feedback.textContent=`Анализ не прочитан: ${err.message}`;output.replaceChildren();}}
 }
 async function analyze(){
  if(!prepared||controller)return;
  if(!Number.isInteger(state.maxScenarios)||state.maxScenarios<1||state.maxScenarios>2048){feedback.textContent='Лимит сценариев должен быть от 1 до 2048.';return}
  controller=new AbortController();start.disabled=true;cancel.disabled=false;feedback.textContent='Выполняется ограниченный анализ…';output.replaceChildren();clearGraphs();
  try{const result=await send('/admin/impacts','POST',{candidate_version_id:prepared.version_id,requester_id:state.requesterID,max_scenarios:state.maxScenarios,virtual_absent_user_ids:state.virtualIDs||[],focus_resource_ids:state.focusResourceID?[state.focusResourceID]:[]},{signal:controller.signal});if(disposed)return;
   state.reportID=result.id;state.report=result;state.selected='';onIDChange(result.id);await refresh();
  }catch(err){if(!disposed)feedback.textContent=err.name==='AbortError'?'Анализ отменён. Готового полного отчёта нет.':`Технический сбой анализа: ${err.message}`}
  finally{controller=null;if(!disposed){start.disabled=!prepared;cancel.disabled=true}}
 }
 function show(){
  clearGraphs();output.replaceChildren();const report=state.report;if(!report)return;
  output.append(node('p',report.focus_resource_ids?.length?'Область: '+report.focus_resource_ids.map(id=>state.afterGraph.resources?.find(r=>r.id===id)?.name||id).join(', '):scoped?'Область: доступные ресурсы':'Область: весь каталог'));
  output.append(node('p',`Анализ ${report.id} · кандидат ${report.candidate_version_id} · база ${report.base_version_id||'нет'} · ревизия черновика ${report.draft_revision||'снимок'}`));
  output.append(node('p',`Дата ${report.availability_date} · доступность ${report.availability_revision} · ${report.plan.pairs.length} допустимых пар · рассчитано ${report.completed}, технических сбоев ${report.failed}, пропущено ${report.skipped} из ${report.plan.total_scenarios}`));
  output.append(node('p',report.complete?'Исследование завершено в указанной области.':`Исследование неполное: ${report.incomplete_reason}` ,report.complete?'good':'order-warning'));
  if(stale())output.append(node('p',`Отчёт устарел или относится к другому снимку: ${(report.stale_reasons||[]).join(', ')||'изменён черновик / выбран другая версия'}. Подготовьте и анализируйте актуальную версию.`,'order-warning impact-stale'));
  const coverage=node('details');coverage.append(node('summary','Охват, границы и добавленные/удалённые пары'));
  coverage.append(node('p',`Сроки: ${report.plan.durations.map(n=>n??'не указан').join(', ')}. Цели: ${report.plan.purposes.map(s=>s||'не указана').join(', ')}.`));
  for(const p of report.plan.pairs.filter(p=>p.before!==p.after))coverage.append(node('p',`${p.resource_id} / ${p.access_id}: ${p.before?'удалена':'добавлена'} допустимая пара`));output.append(coverage);
  const filters=node('div','','row');const filter=node('select');filter.setAttribute('aria-label','Фильтр последствий');
  for(const [value,label] of [['changed','Изменения маршрута'],['all','Все сценарии'],['unresolved','Неразрешённые'],['failed','Технические сбои'],['renamed','Переименования'],['pairs','Разная доступность сторон']])filter.add(new Option(label,value));filter.value=state.filter||'changed';filter.onchange=()=>{state.filter=filter.value;show()};filters.append(filter);
  const search=node('input');search.type='search';search.setAttribute('aria-label','Поиск последствий');search.placeholder='Ресурс, доступ, цель';search.value=state.query||'';filters.append(search);output.append(filters);
  const tableBox=node('div','','impact-table-wrap'),table=node('table','','impact-table'),head=node('thead'),header=node('tr');for(const title of ['Заявка','До','После','Разница','Действие'])header.append(node('th',title));head.append(header);table.append(head);const body=node('tbody');table.append(body);tableBox.append(table);output.append(tableBox);
  const pagination=node('div','','row');output.append(pagination);
  const detail=node('section','','impact-detail');output.append(detail);
  const resourceLabel=id=>{for(const graph of [state.afterGraph,state.beforeGraph]){const resource=graph?.resources?.find(r=>r.id===id);if(resource)return optionLabel(graph,'resources',resource);}return id};
  const accessLabel=id=>[state.afterGraph,state.beforeGraph].flatMap(g=>g?.categories?.flatMap(c=>c.access_types||[])||[]).find(a=>a.id===id)?.name||id;
  const knownPurposes=new Set([state.afterGraph,state.beforeGraph].flatMap(g=>[...(g?.policies||[]),...(g?.layouts||[])].flatMap(item=>(item.conditions||[]).flatMap(c=>c.kind==='purpose_eq'?[c.value]:c.kind==='purpose_in'?c.value:[]))));
  const purposeLabel=value=>!value?'не указана':!knownPurposes.has(value)&&value.startsWith('__impact_other__')?'другая цель (проверочный вариант)':state.afterGraph.purpose_values?.find(p=>p.id===value)?.name||value;
  function rows(){body.replaceChildren();pagination.replaceChildren();const visible=impactRows(report,state.filter||'changed',state.query||'',state.afterGraph);const offset=Math.min(state.offset||0,Math.max(0,Math.ceil(visible.length/50)-1)*50);state.offset=offset;
   for(const row of visible.slice(offset,offset+50)){const tr=node('tr');tr.dataset.scenarioId=row.id;
    tr.append(node('td',`${resourceLabel(row.request.resource_id)} · ${accessLabel(row.request.access_type_id)} · срок ${row.request.duration_days??'не указан'} · цель ${purposeLabel(row.request.purpose)}${row.virtual?' · виртуальное отсутствие':''}`));
    tr.append(node('td',labels[row.before.status]||row.before.status),node('td',labels[row.after.status]||row.after.status),node('td',row.failed?'Технический сбой':(row.difference.changes||[]).map(c=>changeLabels[c.kind]||c.kind).join(', ')||'Без изменений'));
    const cell=node('td');cell.append(button('До / после',()=>select(row)));tr.append(cell);body.append(tr);
   }
   pagination.append(node('p',`Показано ${visible.length?offset+1:0}–${Math.min(offset+50,visible.length)} из ${visible.length}`));
   const prev=button('Предыдущие сценарии',()=>{state.offset=Math.max(0,offset-50);rows()}),next=button('Следующие сценарии',()=>{state.offset=offset+50;rows()});prev.disabled=offset===0;next.disabled=offset+50>=visible.length;pagination.append(prev,next);
  }
  search.oninput=()=>{state.query=search.value;state.offset=0;rows()};rows();
  function select(row){state.selected=row.id;clearGraphs();detail.replaceChildren();detail.append(node('h3',`Сценарий ${row.id}: до / после`));
   if(row.failed){detail.append(node('p',`Технический сбой: ${row.before.error||row.after.error}. Это не отсутствие согласующего.`,'order-warning'));return}
   if(row.before.result&&row.after.result)diffView(detail,{active:row.before.result,candidate:row.after.result,difference:row.difference},state.afterGraph,state.beforeGraph);
   else detail.append(node('p',`${labels[row.before.status]} → ${labels[row.after.status]}`));
   for(const [label,side,g] of [['До',row.before,state.beforeGraph],['После',row.after,state.afterGraph]])if(side.result)renderRoute(detail,side.result,g,label);
   const explain=button('Показать основание выбранного случая',async()=>{
    explain.disabled=true;const explanationBox=node('div');detail.append(explanationBox);
    try{const result=await send(`/admin/impacts/${encodeURIComponent(report.id)}/cases/${encodeURIComponent(row.id)}/explain`,'POST',{});if(disposed||state.selected!==row.id)return;
     for(const [label,side,g] of [['До',result.before,state.beforeGraph],['После',result.after,state.afterGraph]]){
      const section=node('section','','impact-explanation');section.append(node('h4',label+' · объяснение на закреплённых входах'));explanationBox.append(section);
      if(side.result)renderRoute(section,side.result,g,'Маршрут с основаниями');if(side.diagnostics)renderDiagnostics(section,side.diagnostics,g);
      if(side.trace){section.append(node('p',`Время, мкс: всего ${side.trace.total_micros}, PBAC ${side.trace.pbac_micros}, отношения ${side.trace.relations_micros}; вызовов отношений ${side.trace.relation_calls}`,'hint'));
       const trace=node('ol','','search-trace');for(const event of side.trace.events)trace.append(node('li',`${traceLabels[event.kind]||event.kind} · ${g.people?.find(p=>p.id===event.person_id)?.name||event.person_id||''}${event.neighbor_id?' → '+(g.people?.find(p=>p.id===event.neighbor_id)?.name||event.neighbor_id):''}${event.relation_kind?' · '+event.relation_kind:''} · ${event.policy_task_id}`));section.append(trace);if(side.trace.truncated)section.append(node('p','История поиска ограничена; маршрут не урезан.','order-warning'));
      }
      for(const stage of side.result?.Ready||[])for(const task of stage.Tasks){
       section.append(button(`Исходная политика: ${g.policies?.find(p=>p.id===task.PolicyID)?.name||task.PolicyID}`,()=>openRecord(section,g,'policies',task.PolicyID,label==='После')));
       const basis=node('div','','impact-basis');section.append(basis);section.append(button('Граф основания задачи '+task.PolicyTaskID,()=>{
        basis.replaceChildren();const subset=basisGraph(g,task,row.request.resource_id);const graph=mountGraphWorkspace(basis,{graph:subset,context:`impact:${report.id}:${row.id}:${label}:${task.ID}`,readOnly:true,onEdit:()=>{},onCommit:()=>{},onDelete:()=>{}});graphs.push(graph);
       }));
       const configured=g.policies?.flatMap(p=>p.tasks||[]).find(t=>t.id===task.PolicyTaskID);
       if(configured?.source==='reverse_uses')for(const use of g.uses||[])if(use.provider_id===row.request.resource_id&&use.consumer_id===task.ApprovalResourceID)section.append(button('Исходное использование: '+use.id,()=>openRecord(section,g,'uses',use.id,label==='После')));
       const records=new Set();for(const candidate of task.Evidence||[])for(const path of candidate.Paths||[])for(const step of path)records.add(JSON.stringify([step.Kind,step.ID]));
       for(const record of records){const [kind,id]=JSON.parse(record),collection={assignment:'assignments',membership:'memberships',replacement:'replacements'}[kind];if(collection)section.append(button('Исходная связь: '+id,()=>openRecord(section,g,collection,id,label==='После')))}
      }
     }
    }catch(err){if(!disposed)explanationBox.append(node('p','Объяснение не выполнено: '+err.message,'order-warning'))}
   });explain.disabled=!!stale();detail.append(explain);detail.scrollIntoView({block:'nearest'});detail.tabIndex=-1;detail.focus({preventScroll:true});
  }
  function openRecord(section,g,collection,id,candidate){const record=g[collection]?.find(r=>r.id===id);const box=node('div','','subcard impact-source');box.append(node('h4','Исходная запись закреплённого снимка'));if(record){
   const named=(collection,id)=>g[collection]?.find(r=>r.id===id)?.name||id;
   if(collection==='policies'){box.append(node('p',record.name));box.append(node('p',record.conditions.length?record.conditions.map(c=>conditionText(c,g)).join(' И '):'Общее правило'));for(const task of record.tasks||[])box.append(node('p',configuredTaskLabel(record,task,g)));}
   if(collection==='assignments')box.append(node('p',`${named('resources',record.resource_id)} · ${named('roles',record.role_id)} → ${named(record.subject_kind==='group'?'groups':'people',record.subject_id)}`));
   if(collection==='memberships')box.append(node('p',`${named('people',record.person_id)} входит в ${named('groups',record.group_id)}`));
   if(collection==='replacements')box.append(node('p',`${named('people',record.person_id)} → ${named('people',record.replacement_person_id)} · ${record.kind}`));
   if(collection==='uses')box.append(node('p',`${named('resources',record.consumer_id)} использует ${named('resources',record.provider_id)} · порядок ${record.order||'не задан'}`));
  }const technical=node('details');technical.append(node('summary','Технические поля исходной записи'),node('pre',JSON.stringify(record,null,2)));box.append(technical);if(candidate&&draft?.id===report.draft_id&&!stale())box.append(button('Исправить в черновике',()=>onEdit(collection,id)));section.append(box)}
 }
 if(state.reportID){if(state.report?.id===state.reportID&&state.afterGraph&&(state.beforeGraph||!state.report.base_version_id))show();else refresh();}
 return {destroy(){disposed=true;controller?.abort();clearGraphs()}};
}
