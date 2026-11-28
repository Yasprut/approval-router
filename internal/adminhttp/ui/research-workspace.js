import {buildTestRequest} from './form-state.js';
import {coverageAdvice,requestCompatibility,validateScenarioFile} from './research-model.js';
const node=(tag,text='',cls='')=>{const element=document.createElement(tag);element.textContent=text;element.className=cls;return element;};
const download=(filename,value)=>{const url=URL.createObjectURL(new Blob([JSON.stringify(value,null,2)],{type:'application/json'}));const a=node('a');a.href=url;a.download=filename;a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);};
export function mountResearchWorkspace(parent,{state,api,render,message,changeTestRequest}){
  const prepared=state.prepared,graph=prepared.graph,versionID=prepared.version_id;
  const section=node('section','','card research-workspace');section.append(node('h2','Дополнительные проверочные сценарии'),node('p','Сохраняются в этом браузере для исходного черновика и экспортируются в JSON. Независимое ожидание задаётся вручную. Эти сценарии не меняют обязательный набор и не разрешают публикацию.','hint'));
  const key='router-research-v1:'+encodeURIComponent(prepared.source?.draft_id||state.draft?.id||'standalone');let scenarios=[];
  try{const saved=localStorage.getItem(key);if(saved)scenarios=validateScenarioFile(JSON.parse(saved));}catch{section.append(node('p','Сохранённые сценарии не удалось прочитать. Экспортируйте имеющуюся копию; новый сценарий не перезапишет повреждённый файл автоматически.','field-error'));}
  const draft=state.researchDraft||={title:'',state:'ready',reason_code:'',note:''};
  function input(label,value,update){const wrap=node('label',label,'field'),control=node('input');control.value=value;control.setAttribute('aria-label',label);control.oninput=()=>update(control.value);wrap.append(control);section.append(wrap);return control;}
  input('Название проверочного сценария',draft.title,v=>draft.title=v);
  const wrap=node('label','Ожидаемый результат','field'),expectation=node('select');expectation.setAttribute('aria-label','Ожидаемый результат');expectation.add(new Option('Готовый маршрут','ready'));expectation.add(new Option('Маршрут не построен','unresolved'));expectation.value=draft.state;expectation.onchange=()=>draft.state=expectation.value;wrap.append(expectation);section.append(wrap);
  input('Ожидаемый код причины (для неготового маршрута)',draft.reason_code,v=>draft.reason_code=v);
  input('Независимое ожидание: задачи и согласующие',draft.note,v=>draft.note=v);
  section.append(node('p','Укажите ожидаемые задачи, режим и людей по бизнес-требованию. Автоматически проверяются готовность и введённый код причины; текстовое ожидание сверяете с маршрутом самостоятельно.','hint'));
  const actions=node('div','','row');const save=node('button','Сохранить проверочный сценарий','action secondary');
  function persist(next){const validated=validateScenarioFile({format_version:1,scenarios:next});localStorage.setItem(key,JSON.stringify({format_version:1,scenarios:validated}));}
  save.onclick=()=>{
    try{
      const validation=buildTestRequest(state.testRequest,graph),compatibility=requestCompatibility(state.testRequest,state.testVirtualIDs||[],graph);
      if(!validation.request||Object.keys(compatibility).length)throw new Error('Исправьте поля проверочной заявки и виртуальные отсутствия.');
      if(!draft.title.trim()||!draft.note.trim())throw new Error('Введите название и независимое ожидание.');
      if(draft.state==='unresolved'&&!draft.reason_code.trim())throw new Error('Для неготового маршрута укажите ожидаемый код причины.');
      const entry={title:draft.title,request:structuredClone(state.testRequest),virtual_ids:[...(state.testVirtualIDs||[])],expectation:{state:draft.state,reason_code:draft.state==='unresolved'?draft.reason_code.trim():'',note:draft.note},source:versionID};
      const saved=localStorage.getItem(key);const current=saved?validateScenarioFile(JSON.parse(saved)):[];persist([...current,entry]);render();message('Сценарий сохранён локально с вашим ожиданием. Обязательный набор не изменён.');
    }catch(error){message('Сценарий не сохранён: '+error.message,'error');}
  };
  const exportButton=node('button','Экспортировать дополнительные сценарии','action secondary');exportButton.onclick=()=>download('router-research-scenarios.json',{format_version:1,scenarios});actions.append(save,exportButton);section.append(actions);
  const file=node('input');file.type='file';file.accept='application/json,.json';file.setAttribute('aria-label','Импортировать дополнительные сценарии');file.onchange=async()=>{
    const selected=file.files[0];if(!selected)return;
    try{if(selected.size>128*1024)throw new Error('Файл больше 128 КиБ.');const imported=validateScenarioFile(JSON.parse(await selected.text()));if(state.prepared!==prepared)return;const saved=localStorage.getItem(key);const current=saved?validateScenarioFile(JSON.parse(saved)):[];persist([...current,...imported]);render();message('Сценарии добавлены. Проверьте ссылки и независимые ожидания на выбранном снимке.');}catch(error){message('Файл не импортирован: '+error.message,'error');}
  };section.append(file);
  const list=node('details');list.append(node('summary',`Сохранённые дополнительные сценарии: ${scenarios.length}`));
  for(const [index,item] of scenarios.entries()){
    const row=node('div','','subcard');row.append(node('strong',item.title),node('p',item.expectation.note));const apply=node('button','Повторить: '+item.title,'action secondary');apply.onclick=()=>{state.testRequest=structuredClone(item.request);state.testVirtualIDs=[...item.virtual_ids];changeTestRequest('purpose',item.request.purpose);state.testExpectation=structuredClone(item.expectation);state.testCompatibility=requestCompatibility(state.testRequest,state.testVirtualIDs,graph);state.testErrors={...state.testCompatibility};render();message('Заявка и независимое ожидание выбраны. Требуется новый расчёт.');};
    const remove=node('button','Удалить локальный сценарий: '+item.title,'action danger');remove.onclick=()=>{try{const saved=localStorage.getItem(key);const current=saved?validateScenarioFile(JSON.parse(saved)):[];const found=current.findIndex(x=>JSON.stringify(x)===JSON.stringify(item));if(found<0)throw new Error('Список уже изменён в другом окне.');current.splice(found,1);persist(current);render();}catch(error){message(error.message,'error');}};row.append(apply,remove);list.append(row);
  }section.append(list);parent.append(section);
  const advisory=node('section','','card coverage-advice');advisory.append(node('h2','Что проверяет обязательный набор'),node('p','Конечный набор заявок не доказывает все границы условий, исключения и замены. Дополнительные сценарии помогают проверить ваши новые правила; это подсказка, а не новый запрет публикации.','hint'));
  const content=node('div','Загрузка состава обязательного набора…');advisory.append(content);parent.append(advisory);
  const refresh=node('button','Обновить сведения об обязательном наборе','action secondary');refresh.onclick=()=>{state.checkSuitePending=null;render();};advisory.append(refresh);
  state.checkSuitePending||=api('/admin/check-suite').catch(error=>{state.checkSuitePending=null;throw error;});
  state.checkSuitePending.then(suite=>{
    if(!content.isConnected||state.prepared?.version_id!==versionID)return;
    const preview=state.preview?.candidate_version_id===versionID?state.preview:null,advice=coverageAdvice(graph,suite,preview);
    content.replaceChildren(node('p',`Обязательных заявок: ${suite.checks?.length||0}. Ресурсов без прямой заявки в наборе: ${advice.resources.length}.`));
    const resources=node('details');resources.append(node('summary','Ресурсы без прямой обязательной заявки'));
    for(const resource of advice.resources){const action=node('button','Проверить ресурс: '+resource.name,'action secondary');action.onclick=()=>{changeTestRequest('resource_id',resource.id);const category=graph.categories?.find(c=>c.id===resource.category_id);changeTestRequest('access_type_id',category?.access_types?.find(a=>!resource.disabled_access_type_ids?.includes(a.id))?.id||'');render();document.querySelector('[data-test-field=resource_id]')?.focus();};resources.append(action);}content.append(resources);
    if(advice.policies){const policies=node('details');policies.append(node('summary',`Правила без задачи в готовых результатах этого предпросмотра: ${advice.policies.length}`),node('p','Отсутствие задачи не доказывает неприменимость правила. Здесь могут быть исключения, неготовые маршруты и условия, не встретившиеся в наборе. Назначьте отдельные проверки.','hint'));for(const policy of advice.policies)policies.append(node('p',policy.name));content.append(policies);}else content.append(node('p','Для наблюдения задач правил выполните обязательный предпросмотр именно этого снимка.','hint'));
  }).catch(error=>{if(content.isConnected)content.textContent='Состав набора не прочитан: '+error.message;});
}
