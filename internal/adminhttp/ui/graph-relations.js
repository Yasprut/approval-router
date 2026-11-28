import {EDGE_TYPES,validateRelation,resourcePath} from './graph-model.js';
import {optionLabel,possibleParents} from './workspace-model.js';

const create=(tag,text='',className='')=>{const element=document.createElement(tag);element.textContent=text;element.className=className;return element;};
// Stage changes only on the explicit submit, so Cancel/Escape retain the graph.
export function editGraphRelation({graph,edge=null,selected=null,type:initialType='',defaults={},fixedFields=[],onCommit}) {
  const dialog=create('dialog','','confirmation graph-relation-dialog');
  dialog.setAttribute('aria-labelledby','graph-relation-title');
  const title=create('h2',edge?'Изменить связь':'Добавить связь');title.id='graph-relation-title';dialog.append(title);
  dialog.append(create('p','Изменение попадёт в текущий черновик. Для применения к рабочим маршрутам нужны сохранение, проверка и публикация.','hint'));
  const form=create('form');dialog.append(form);
  const fields=create('div');
  const error=create('p','','field-error');error.setAttribute('role','alert');
  const choiceLists=new WeakMap();
  function select(parent,label,items,value,change) {
    const caption=create('label',label,'graph-form-field'),input=create('select');
    input.setAttribute('aria-label',label);choiceLists.set(input,items);
    input.add(new Option('— выберите —',''));
    for (const item of items) input.add(new Option(item.name,item.id));
    input.value=value;
    input.setAttribute('aria-required','true');input.setAttribute('aria-describedby','graph-relation-error');
    input.onchange=()=>{error.textContent='';input.setAttribute('aria-invalid','false');change(input.value);};
    caption.append(input);parent.append(caption);return input;
  }
  error.id='graph-relation-error';
  let type=edge?.type||initialType||'assignments';
  const typeInput=select(form,'Тип связи',Object.entries(EDGE_TYPES).map(([id,type])=>({id,name:type.label})),type,value=>{type=value;drawFields();});
  typeInput.disabled=!!edge||!!initialType;
  form.append(fields,error);
  let inputs={};
  function drawFields() {
    fields.replaceChildren();inputs={};
    const values=edge?.record||defaults;
    const resourceID=selected?.type==='resource'?selected.record.id:'';
    const personID=selected?.type==='person'?selected.record.id:'';
    const groupID=selected?.type==='group'?selected.record.id:'';
    const options=collection=>(graph[collection]||[]).map(record=>({id:record.id,name:optionLabel(graph,collection,record)}));
    const resources=(graph.resources||[]).map(resource=>({id:resource.id,name:`${resourcePath(graph,resource.id)} · ${resource.id}`}));
    const pick=(label,key,items,initial)=>{
      inputs[key]=select(fields,label,items,values[key]??initial,()=>{});inputs[key].disabled=fixedFields.includes(key);
      if(items.length>8){const search=create('input');search.type='search';search.placeholder='Имя, путь или ID';search.setAttribute('aria-label',`Поиск: ${label}`);search.oninput=()=>{const value=inputs[key].value;inputs[key].replaceChildren(new Option('— выберите —',''));for(const item of choiceLists.get(inputs[key]))if(item.id===value||`${item.name} ${item.id}`.toLocaleLowerCase('ru').includes(search.value.toLocaleLowerCase('ru')))inputs[key].add(new Option(item.name,item.id));inputs[key].value=value;};if(!inputs[key].disabled)inputs[key].parentElement.prepend(search);}
    };
    if (type==='parent') {
      pick('Дочерний ресурс','resource_id',resources,edge?.id||resourceID);
      if (edge) inputs.resource_id.disabled=true;
      const parents=()=>possibleParents(graph,inputs.resource_id.value).map(resource=>({id:resource.id,name:`${resourcePath(graph,resource.id)} · ${resource.id}`}));
      pick('Структурный родитель','parent_id',[{id:'',name:'Без родителя'},...parents()],values.parent_id||'');
      inputs.parent_id.setAttribute('aria-required','false');
      inputs.resource_id.onchange=()=>{const parent=inputs.parent_id.value;inputs.parent_id.replaceChildren(new Option('Без родителя',''));for(const resource of parents())inputs.parent_id.add(new Option(resource.name,resource.id));inputs.parent_id.value=parents().some(resource=>resource.id===parent)?parent:'';};
      fields.append(create('p','У ресурса один структурный родитель. Выбор нового заменяет прежнюю структурную связь; потомки остаются у ресурса.','hint'));
    }
    if (type==='uses') {
      pick('Использующий ресурс','consumer_id',resources,resourceID);
      pick('Используемый ресурс','provider_id',resources,'');
      const label=create('label','Порядок среди использующих систем','graph-form-field');
      const input=create('input');input.type='text';input.inputMode='numeric';input.value=values.order??0;label.append(input);fields.append(label);inputs.order=input;
      fields.append(create('p','0 — порядок не задан. Для согласования нескольких использующих систем задайте полный порядок у целевого ресурса.','hint'));
    }
    if (type==='assignments') {
      pick('Ресурс','resource_id',resources,resourceID);
      pick('Бизнес-роль','role_id',options('roles'),'');
      pick('Кого назначить','subject_kind',[{id:'person',name:'Человека'},{id:'group',name:'Группу'}],selected?.type==='group'?'group':'person');
      pick('Человек или группа','subject_id',options(inputs.subject_kind.value==='group'?'groups':'people'),inputs.subject_kind.value==='group'?groupID:personID);
      inputs.subject_kind.onchange=()=>{
        const select=inputs.subject_id;select.replaceChildren(new Option('— выберите —',''));
        const choices=options(inputs.subject_kind.value==='group'?'groups':'people');choiceLists.set(select,choices);
        for (const item of choices) select.add(new Option(item.name,item.id));
        const search=select.parentElement.querySelector('input[type=search]');if(search)search.value='';
        error.textContent='';
      };
    }
    if (type==='memberships') {pick('Человек','person_id',options('people'),personID);pick('Группа','group_id',options('groups'),groupID);}
    if (type==='replacements') {
      pick('Отсутствующий человек','person_id',options('people'),personID);
      pick('Замещающий человек','replacement_person_id',options('people'),'');
      pick('Вид замены','kind',[{id:'delegate',name:'Персональный заместитель'},{id:'manager',name:'Руководитель'},{id:'peer',name:'Сопоставимая роль'}],'delegate');
    }
  }
  drawFields();
  const actions=create('div','','row confirmation-actions');
  const cancel=create('button','Отмена','action secondary');cancel.type='button';cancel.onclick=()=>dialog.close();
  const submit=create('button','Применить к черновику','action');submit.type='submit';actions.append(cancel,submit);form.append(actions);
  form.onsubmit=event=>{
    event.preventDefault();
    const values=Object.fromEntries(Object.entries(inputs).map(([key,input])=>[key,input.value]));
    if (type==='uses') values.order=/^\d+$/.test(values.order)?Number(values.order):NaN;
    const issue=validateRelation(graph,type,values,edge?.id);
    if (issue) {error.textContent=issue;for(const input of Object.values(inputs))if(input.getAttribute('aria-required')==='true')input.setAttribute('aria-invalid',String(!input.value));Object.values(inputs).find(input=>!input.value&&!input.disabled&&input.getAttribute('aria-required')==='true')?.focus();return;}
    dialog.close();onCommit(type,values,edge);
  };
  dialog.addEventListener('close',()=>dialog.remove(),{once:true});
  document.body.append(dialog);dialog.showModal();
  return dialog;
}
