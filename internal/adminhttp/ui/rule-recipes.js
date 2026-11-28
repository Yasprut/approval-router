import {createRouteResearch} from './contextual-route-model.js';
import {placementChoices,exceptionChoices} from './authoring-context.js';
import {mountRolePicker} from './role-picker.js';
// Recipes produce ordinary policies. They never select a layout implicitly or
// infer business roles from names such as "Redis" or "security".
export const ruleRecipes = [
  {id:'additional',name:'Дополнительный контроль',description:'Добавить согласование к действующим правилам. Общие задачи сохраняются.',steps:['Выберите ресурс или категорию и вид доступа.','Выберите роль, требование «один/все» и существующий этап общей схемы.','Проверьте целевой ресурс и обычный ресурс: дополнительная задача нужна только в выбранной области.']},
  {id:'attribute',name:'Категория и СУБД / атрибут',description:'Например, дополнительная проверка только для Redis среди баз данных.',steps:['Выберите категорию, текстовый атрибут и его точное значение.','Добавьте задачу в существующий этап общей схемы.','Проверьте совпадающее значение, другое значение и ресурс без атрибута. Значения родителей не наследуются.']},
  {id:'duration',name:'Длительный доступ',description:'Добавить проверку, если срок заявки больше указанного числа дней.',steps:['Выберите область, вид доступа и порог срока.','Разместите дополнительную задачу в общей схеме.','Проверьте срок ниже порога, на пороге, выше него и без срока. При «больше» равенство не подходит.']},
  {id:'exception',name:'Явное исключение задачи',description:'Убрать конкретную задачу в узкой области, сохранив остальные согласования.',steps:['Выберите ресурс или категорию и вид доступа.','Выберите точную задачу другого правила, от которой освобождается запрос.','Проверьте, что эта задача исключена, остальные остались, а за пределами области действует прежнее требование.']}
];
const node=(tag,text='')=>{const element=document.createElement(tag);element.textContent=text;return element;};
export function mountRuleRecipes(parent,{graph,policy,context,newID,onCreate,roleResearch,researchSend,open=false,onToggle=()=>{}}){
  const details=node('details');details.className='rule-recipes';const summary=node('summary','Рецепты создания правил и названия');summary.dataset.focusKey='recipe-summary';details.append(summary);details.open=open;details.addEventListener('toggle',()=>{if(details.isConnected)onToggle(details.open);});
  details.append(node('p','Правило задаёт область, условия и задачи. Общая схема задаёт порядок этапов. Задачи одного этапа параллельны. Все подходящие правила складываются; частное правило само не отменяет общее.'));
  for(const recipe of ruleRecipes){const card=node('section');card.append(node('h4',recipe.name),node('p',recipe.description));const steps=node('ol');for(const text of recipe.steps)steps.append(node('li',text));card.append(steps);const create=node('button','Создать правило: '+recipe.name);create.className='action secondary';create.onclick=()=>openRecipe(recipe);card.append(create);details.append(card);}
  const help=node('a','Подробная методичка');help.href='/operator-guide.html';help.target='_blank';details.append(help);parent.append(details);
  function openRecipe(recipe){
    const dialog=node('dialog');dialog.className='confirmation recipe-dialog';dialog.setAttribute('aria-label',recipe.name);dialog.append(node('h2',recipe.name),node('p','Будет создано отдельное правило. Текущее правило и общая схема сохраняются. Все поля можно проверить и изменить до сохранения.'));
    function input(label,value=''){const wrap=node('label',label),control=node('input');control.value=value;control.setAttribute('aria-label',label);wrap.className='field';wrap.append(control);dialog.append(wrap);return control;}
    function select(label,options,value=''){const wrap=node('label',label),control=node('select');control.setAttribute('aria-label',label);control.add(new Option('— выберите —',''));for(const item of options)control.add(new Option(item.name,item.id));control.value=value;wrap.className='field';wrap.append(control);dialog.append(wrap);return control;}
    const title=input('Название нового правила',recipe.name);
    const scope=select('Область нового правила',[{id:'resource',name:'Конкретный ресурс'},{id:'category',name:'Категория ресурсов'}],context.resource?'resource':'category');
    const category=select('Категория нового правила',graph.categories||[],context.category||graph.resources?.find(r=>r.id===context.resource)?.category_id||'');
    const resource=select('Ресурс нового правила',(graph.resources||[]).filter(r=>r.requestable).map(r=>({id:r.id,name:r.name+' · '+((graph.categories||[]).find(c=>c.id===r.category_id)?.name||r.category_id)})),context.resource||'');
    const access=select('Доступ нового правила',[]);
    const syncScope=()=>{resource.closest('label').hidden=scope.value!=='resource';category.closest('label').hidden=scope.value==='resource';const categoryID=scope.value==='resource'?graph.resources?.find(r=>r.id===resource.value)?.category_id:category.value;const previous=access.value;access.replaceChildren(new Option('— выберите —',''));const disabled=scope.value==='resource'?graph.resources?.find(r=>r.id===resource.value)?.disabled_access_type_ids||[]:[];for(const item of graph.categories?.find(c=>c.id===categoryID)?.access_types||[])if(!disabled.includes(item.id))access.add(new Option(item.name,item.id));if([...access.options].some(o=>o.value===previous))access.value=previous;};
    scope.onchange=syncScope;resource.onchange=syncScope;category.onchange=syncScope;
    let attribute,value,days;
    if(recipe.id==='attribute'){
      scope.value='category';scope.disabled=true;
      attribute=select('Атрибут нового правила',[]);value=input('Значение атрибута нового правила');
      const syncAttribute=()=>{const previous=attribute.value;attribute.replaceChildren(new Option('— выберите —',''));for(const a of graph.categories?.find(c=>c.id===category.value)?.attributes||[])if(a.kind==='string')attribute.add(new Option(a.name,a.id));if([...attribute.options].some(o=>o.value===previous))attribute.value=previous;syncValues();};
      const choices=node('datalist');choices.id=newID('recipe-values');dialog.append(choices);value.setAttribute('list',choices.id);
      const syncValues=()=>{
        const attr=graph.categories?.find(c=>c.id===category.value)?.attributes?.find(a=>a.id===attribute.value),label=value.closest('label'),previous=value.value;choices.replaceChildren();
        if(attr?.restrict_values){const control=node('select');control.setAttribute('aria-label','Значение атрибута нового правила');control.add(new Option('— выберите —',''));for(const item of attr.values||[])control.add(new Option(item.name,item.id));if([...control.options].some(o=>o.value===previous))control.value=previous;value.replaceWith(control);value=control;}
        else{if(value.tagName==='SELECT'){const control=node('input');control.setAttribute('aria-label','Значение атрибута нового правила');control.value=previous;control.setAttribute('list',choices.id);value.replaceWith(control);value=control;}for(const item of attr?.values||[]){const option=node('option');option.value=item.id;option.label=item.name;choices.append(option);}}
      };
      category.onchange=()=>{syncScope();syncAttribute();};attribute.onchange=syncValues;syncAttribute();
    }
    if(recipe.id==='duration'){days=input('Срок больше дней','30');days.inputMode='numeric';}
    let role,mode,position,exception,reason,rolePicker,roleValue='';
    const recipePolicy=()=>{const target=scope.value==='resource'?resource.value:category.value;const conditions=[{kind:scope.value==='resource'?'resource_eq':'category_eq',value:target},{kind:'access_eq',value:access.value}];if(attribute)conditions.push({kind:'resource_attr_eq',attribute:attribute.value,value:value.value});if(days)conditions.push({kind:'duration_gt',value:Number(days.value)});return {conditions};};
    if(recipe.id==='exception'){reason=input('Причина исключения');exception=select('Исключаемая задача',[]);}
    else{
      const roleHost=node('div');dialog.append(roleHost);rolePicker=mountRolePicker(roleHost,{getGraph:()=>graph,getPolicy:recipePolicy,getSource:()=>'target',getValue:()=>roleValue,onChange:next=>roleValue=next,research:roleResearch,label:'Роль новой задачи',allowFix:false});role=rolePicker.element.querySelector('select');mode=select('Согласия новой задачи',[{id:'any_one',name:'Достаточно одного'},{id:'all',name:'Нужны все'}],'any_one');
      position=select('Этап новой задачи',[]);
      dialog.append(node('p','Этап выбран явно. Ресурсу должна быть назначена схема, содержащая этот этап. Для отсутствующего владельца настройте шаблон замены после создания правила.'));
    }
    const researchStatus=node('p');researchStatus.className='hint';researchStatus.setAttribute('role','status');dialog.append(researchStatus);
    const uncertainty=node('details');uncertainty.append(node('summary','Подробности неопределённости'));dialog.append(uncertainty);
    const temporaryID=newID('recipe-context');let liveChoices=[];
    const research=createRouteResearch({send:researchSend,path:recipe.id==='exception'?'/admin/policy-interactions':'/admin/policy-context',onChange:drawChoices,delay:650});
    function drawChoices(){
      if(!dialog.isConnected)return;const snapshot=research.snapshot,control=exception||position,previous=control.value;
      if(exception){const choices=exceptionChoices(graph,snapshot.result);liveChoices=choices.available.map(x=>({id:x.task.id,name:x.name}));uncertainty.replaceChildren(node('summary',`Применимость не установлена: ${snapshot.result?choices.unknown.length:0}`));if(snapshot.result)for(const item of choices.unknown)uncertainty.append(node('p',item.name));}
      else liveChoices=placementChoices(graph,snapshot.result,'target',temporaryID);
      control.replaceChildren(new Option('— выберите —',''));for(const choice of liveChoices)control.add(new Option(choice.name,choice.id));
      if(previous&&!liveChoices.some(x=>x.id===previous)){const option=new Option('Прежний выбор: требуется проверка',previous);option.disabled=true;control.add(option);}control.value=previous;
      control.disabled=!!exception&&(!snapshot.result||snapshot.pending);
      researchStatus.textContent=snapshot.pending?'Исследуем область и совместные условия…':'Сначала выберите область и вид доступа.';
      if(snapshot.error)researchStatus.textContent=snapshot.error;
      else if(snapshot.result)researchStatus.textContent='Варианты относятся к выбранной области. Условия политик и итоговый маршрут проверяются отдельно.';
    }
    function syncResearch(){
      rolePicker?.sync();const area=recipePolicy();
      if(!area.conditions[0].value||!access.value){research.clear();drawChoices();return;}
      const next=structuredClone(graph);next.policies.push({id:temporaryID,name:'Исследование нового правила',...area,tasks:[]});
      research.sync({graph:next,policy_id:temporaryID});
    }
    syncScope();dialog.addEventListener('input',event=>{if(!event.target.closest('.role-picker'))syncResearch();});dialog.addEventListener('change',event=>{if(!event.target.closest('.role-picker'))syncResearch();});const error=node('p');error.className='field-error';error.setAttribute('role','alert');dialog.append(error);
    const actions=node('div');actions.className='row';const cancel=node('button','Отмена');cancel.onclick=()=>dialog.close();const commit=node('button','Создать правило');commit.className='action';commit.onclick=()=>{
      const target=scope.value==='resource'?resource.value:category.value;
      if(!liveChoices.some(x=>x.id===(exception||position).value)){error.textContent='Выберите подтверждённый вариант для текущей области.';return;}
      if(rolePicker&&!rolePicker.canCommit()){error.textContent='Проверьте назначения и выберите роль с исходными согласующими для этой области.';return;}
      if(!title.value.trim()||!target||!access.value||recipe.id==='attribute'&&(!attribute.value||!value.value)||recipe.id==='exception'&&!exception.value||recipe.id!=='exception'&&(!role.value||!position.value)){error.textContent='Заполните название, область, доступ и настройки задачи.';return;}
      if(days&&(!/^\d+$/.test(days.value)||!Number.isSafeInteger(Number(days.value))||Number(days.value)>4294967295)){error.textContent='Порог должен быть целым числом от 0 до 4 294 967 295.';return;}
      const attr=attribute&&graph.categories.find(c=>c.id===category.value)?.attributes?.find(a=>a.id===attribute.value);
      if(attr?.restrict_values&&!attr.values?.some(v=>v.id===value.value)){error.textContent='Выберите допустимый код значения из подсказок атрибута.';return;}
      const conditions=[{kind:scope.value==='resource'?'resource_eq':'category_eq',value:target},{kind:'access_eq',value:access.value}];
      if(attribute)conditions.push({kind:'resource_attr_eq',attribute:attribute.value,value:value.value});if(days)conditions.push({kind:'duration_gt',value:Number(days.value)});
      const protectedTask=exception&&(graph.policies||[]).some(p=>p.protected&&p.tasks?.some(t=>t.id===exception.value));
      if(protectedTask&&!reason.value.trim()){error.textContent='Укажите причину исключения защищённого требования.';return;}
      if(reason?.value.trim())graph.policy_semantics_version=Math.max(4,graph.policy_semantics_version||1);
      const created={...(reason?.value.trim()?{exception_reason:reason.value.trim()}:{}),id:newID('policy'),name:title.value.trim(),conditions,tasks:role?[{id:newID('task'),source:'target',role_id:role.value,mode:mode.value,position:position.value}]:[],exclude_task_ids:exception?[exception.value]:[]};
      if(position&&(graph.common_stages||[]).some(s=>s.id===position.value))graph.policy_semantics_version=Math.max(5,graph.policy_semantics_version||1);
      dialog.close();onCreate(created);
    };actions.append(cancel,commit);dialog.append(actions);dialog.addEventListener('close',()=>{research.clear();rolePicker?.dispose();dialog.remove();},{once:true});document.body.append(dialog);dialog.showModal();syncResearch();title.focus();
  }
}
