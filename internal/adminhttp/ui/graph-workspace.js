import {graphModel,resourceTree,resourcePath,graphView,focusedView,withoutHiddenNodes,compactLayout,autoLayout,nodeBounds,fittedCamera,zoomCamera,edgeGeometry,validPosition,nodeKey,NODE_WIDTH,NODE_HEIGHT,NODE_TYPES,EDGE_TYPES} from './graph-model.js';
import {graphSettings,saveGraphSettings} from './graph-settings.js';
import {editGraphRelation} from './graph-relations.js';

const svgNS='http://www.w3.org/2000/svg';
const make=(tag,text='',className='')=>{const element=document.createElement(tag);element.textContent=text;element.className=className;return element;};
function svgElement(tag,attributes={}) {
  const element=document.createElementNS(svgNS,tag);
  for (const [key,value] of Object.entries(attributes)) element.setAttribute(key,String(value));
  return element;
}
function action(label,handler,className='secondary') {
  const button=make('button',label,`action ${className}`);button.type='button';button.onclick=handler;return button;
}
function check(parent,label,value,handler) {
  const caption=make('label',label,'graph-check'),input=make('input');input.type='checkbox';input.checked=value;
  input.onchange=()=>handler(input.checked);caption.prepend(input);parent.append(caption);return input;
}
const short=(value,length=32)=>Array.from(String(value)).length>length?Array.from(String(value)).slice(0,length-1).join('')+'…':value;
function titleLines(text) {
  const chars=Array.from(text),lines=[];
  while (chars.length&&lines.length<2) {
    let size=Math.min(27,chars.length);
    if (chars.length>size) {const space=chars.slice(0,size).lastIndexOf(' ');if(space>12)size=space;}
    lines.push(chars.splice(0,size).join('').trim());
    while (chars[0]===' ') chars.shift();
  }
  if (chars.length) lines[1]=short(lines[1],25)+'…';
  return lines;
}

export function mountGraphWorkspace(root,{graph,context,readOnly,onEdit,onCommit,onDelete,initialSelection='',revealSelection=false,focusSelection=false,onSelection=()=>{}}) {
  const model=graphModel(graph),settings=graphSettings(context,model);
  const fullAutomatic=autoLayout(model);
  for (const key of Object.keys(settings.positions)) if (!model.byKey.has(key)) delete settings.positions[key];
  if (settings.scope&&!model.byKey.has(nodeKey('resource',settings.scope))) settings.scope='';
  if(settings.focusKey&&!model.byKey.has(settings.focusKey))settings.focusKey='';
  if (settings.selected&&!model.byKey.has(settings.selected.key)&&!model.edges.some(edge=>edge.key===settings.selected.key)) settings.selected=null;
  if(initialSelection&&model.byKey.has(initialSelection))settings.selected={kind:'node',key:initialSelection};
  else if(initialSelection&&model.edges.some(edge=>edge.key===initialSelection))settings.selected={kind:'edge',key:initialSelection};
  if(revealSelection){settings.scope='';settings.focusKey='';}
  if(focusSelection&&model.byKey.has(initialSelection)){settings.scope='';settings.focusKey=initialSelection;settings.focusDepth=1;}
  let view,automatic,positions,camera,width=800,height=580,gesture=null,timer=null,frame=null,disposed=false,dialog=null;
  const viewKey=()=>settings.focusKey?'focus:'+settings.focusKey:settings.scope?'branch:'+settings.scope:'catalog';
  const isLocal=()=>viewKey()!=='catalog';
  function localSettings() {
    if(!isLocal())return null;
    return settings.localViews[viewKey()]||= {positions:{},layers:{...settings.layers},hidden:[],undo:[]};
  }
  const positionSettings=()=>localSettings()||settings;
  const currentLayers=()=>localSettings()?.layers||settings.layers;
  const currentUndo=()=>positionSettings().undo;
  const workspace=make('section','','graph-workspace');workspace.setAttribute('aria-label','Рабочая область графа');root.append(workspace);
  const toolbar=make('div','','graph-toolbar');workspace.append(toolbar);
  const scopeLabel=make('strong','','graph-scope');toolbar.append(scopeLabel);
  const back=action('Весь каталог',()=>changeScope(''));toolbar.append(back);
  const focus=action('Сфокусироваться на узле',()=>changeFocus(selectedNode()?.key));toolbar.append(focus);
  const depthLabel=make('label','Окружение','graph-form-field'),depth=make('select');depthLabel.append(depth);toolbar.append(depthLabel);
  for(const [value,label] of [['0','Только узел'],['1','Прямые связи'],['2','Два шага связей']])depth.add(new Option(label,value));
  depth.onchange=()=>{settings.focusDepth=Number(depth.value);rebuild();fit();persist();};
  const restore=action('Показать скрытые',()=>{localSettings().hidden=[];rebuild();fit();persist();});toolbar.append(restore);
  const fullscreen=action('Расширить граф',()=>{workspace.classList.toggle('graph-expanded');fullscreen.textContent=workspace.classList.contains('graph-expanded')?'Показать панели':'Расширить граф';});toolbar.append(fullscreen);
  const add=action('Добавить связь',()=>openRelation(),'action');add.disabled=readOnly||!model.nodes.length;toolbar.append(add);
  const layers=make('fieldset','','graph-layers'),legend=make('legend','Слои связей');layers.append(legend);workspace.append(layers);
  for (const [type,style] of Object.entries(EDGE_TYPES)) {
    const count=model.edges.filter(edge=>edge.type===type).length;
    const input=check(layers,`${style.label} (${count})`,currentLayers()[type],checked=>{currentLayers()[type]=checked;rebuild();if(isLocal())fit();persist();});
    input.dataset.layer=type;input.parentElement.style.setProperty('--edge-color',style.color);
  }
  const boundaryInput=check(layers,'Внешние связи ветви',settings.showBoundary,checked=>{settings.showBoundary=checked;rebuild();fit();persist();});
  boundaryInput.dataset.boundary='true';
  const columns=make('div','','graph-columns');workspace.append(columns);
  const treePane=make('aside','','graph-tree-pane');treePane.setAttribute('aria-label','Дерево ресурсов');columns.append(treePane);
  const centre=make('div','','graph-centre');columns.append(centre);
  const controls=make('div','','graph-camera-controls');centre.append(controls);
  controls.append(action('−',()=>zoom(1/1.25)),action('+',()=>zoom(1.25)));
  controls.children[0].setAttribute('aria-label','Уменьшить масштаб');controls.children[1].setAttribute('aria-label','Увеличить масштаб');
  const percent=make('output','','graph-percent');percent.setAttribute('aria-label','Масштаб графа');controls.append(percent);
  const centreButton=action('К выбранному',()=>centreSelected());
  controls.append(action('Вписать всё',()=>fit()),centreButton,action('100%',()=>setCamera(zoomCamera(camera,1/camera.scale,{x:width/2,y:height/2}))));
  const auto=action('Автораскладка',()=>{
    checkpoint();positionSettings().positions={};positions={...automatic};fit();paintScene();paintInspector();persist('Восстановлена автораскладка текущего вида. Отношения не изменены.');
  });controls.append(auto);
  const undo=action('Отменить перемещение',()=>{
    if (!currentUndo().length) return;
    positionSettings().positions=currentUndo().pop();positions={...automatic,...positionSettings().positions};paintScene();paintInspector();persist('Перемещение отменено.');
  });controls.append(undo);
  const surface=make('div','','graph-surface');centre.append(surface);
  const svg=svgElement('svg',{role:'group','aria-label':'Граф ресурсов и связей',tabindex:0,'aria-describedby':'graph-shortcuts'});surface.append(svg);
  const shortcuts=make('p','Колесо — масштаб; пустое место — перемещение полотна; узел — перетаскивание. Клавиатура: Enter — выбрать; стрелки на узле — переместить, Shift — шаг крупнее; стрелки на полотне — обзор; +/− — масштаб; 0 — вписать; Escape — отменить перетаскивание.','graph-shortcuts');shortcuts.id='graph-shortcuts';centre.append(shortcuts);
  const live=make('p','','graph-live');live.setAttribute('role','status');live.setAttribute('aria-live','polite');centre.append(live);
  const inspector=make('aside','','graph-inspector');inspector.setAttribute('aria-label','Выбранный объект');columns.append(inspector);

  function persist(text='') {
    clearTimeout(timer);timer=null;
    if (camera) settings.cameras[viewKey()]={...camera,viewportWidth:width,viewportHeight:height};
    const saved=saveGraphSettings(context,settings);
    if (text) live.textContent=saved?text:'Положение изменено в текущем сеансе. Браузер не разрешил сохранить настройки.';
    undo.disabled=!currentUndo().length;
  }
  function schedulePersist() {clearTimeout(timer);timer=setTimeout(()=>persist(),250);}
  function checkpoint() {const stack=currentUndo();stack.push(structuredClone(positionSettings().positions));if(stack.length>20)stack.shift();}
  function selectedNode() {return settings.selected?.kind==='node'?model.byKey.get(settings.selected.key):null;}
  function selectedEdge() {return settings.selected?.kind==='edge'?model.edges.find(edge=>edge.key===settings.selected.key):null;}
  function select(kind,key,{centre=false}={}) {
    settings.selected={kind,key};paintSelection();paintTree();paintInspector();persist();onSelection(kind,key);
    if (centre) centreSelected();
  }
  function setCamera(value) {camera=value;transform();schedulePersist();}
  function transform() {
    if (!camera) return;
    const scene=svg.querySelector('[data-scene]');if(scene)scene.setAttribute('transform',`translate(${camera.x} ${camera.y}) scale(${camera.scale})`);
    percent.textContent=`${(camera.scale*100).toFixed(camera.scale<0.1?1:0)}%`;
    svg.dataset.scale=String(camera.scale);svg.dataset.cameraX=String(camera.x);svg.dataset.cameraY=String(camera.y);
  }
  function zoom(factor,anchor={x:width/2,y:height/2}) {setCamera(zoomCamera(camera,factor,anchor));}
  function sceneBounds() {
    const bounds=nodeBounds(view.nodes,positions);
    // Include same-column edge loops, not only node rectangles, in a fit.
    return {...bounds,width:bounds.width+100};
  }
  function fit() {setCamera(fittedCamera(sceneBounds(),width,height));}
  function centreSelected() {
    const node=selectedNode(),edge=selectedEdge();
    const keys=node?[node.key]:edge?[edge.from,edge.to]:[];
    if (!keys.length) return;
    if (!keys.every(key=>view.nodes.some(node=>node.key===key))) {
      if(isLocal()) {
        if(edge)settings.focusDepth=Math.max(1,settings.focusDepth);
        changeFocus(keys[0]);
        if(edge){currentLayers()[edge.type]=true;rebuild();}
      } else changeScope('');
    }
    const bounds=nodeBounds(keys.map(key=>model.byKey.get(key)),positions);
    setCamera({...camera,x:width/2-(bounds.x+bounds.width/2)*camera.scale,y:height/2-(bounds.y+bounds.height/2)*camera.scale,mode:'manual'});
  }
  function changeScope(scope) {
    finishGesture(true);persist();settings.scope=scope;settings.focusKey='';
    rebuild();camera=restoredCamera();
    transform();paintInspector();persist();
  }
  function changeFocus(key) {
    if(!key||!model.byKey.has(key))return;
    finishGesture(true);persist();settings.focusKey=key;settings.scope='';
    localSettings().hidden=localSettings().hidden.filter(item=>item!==key);
    rebuild();camera=restoredCamera();transform();paintInspector();persist();
  }
  function rebuild() {
    const local=localSettings(),enabled=currentLayers();
    view=settings.focusKey?focusedView(model,settings.focusKey,settings.focusDepth,enabled,local.hidden)
      :withoutHiddenNodes(graphView(model,settings.scope,settings.showBoundary,enabled),local?.hidden);
    automatic=isLocal()?compactLayout(model,view):fullAutomatic;
    positions={...automatic,...positionSettings().positions};
    scopeLabel.textContent=settings.focusKey?`Фокус: ${model.byKey.get(settings.focusKey).record.name}`:settings.scope?`Ветвь: ${resourcePath(graph,settings.scope)}`:'Весь каталог';
    back.hidden=!isLocal();boundaryInput.disabled=!settings.scope;
    boundaryInput.parentElement.hidden=!!settings.focusKey;
    depthLabel.hidden=!settings.focusKey;depth.value=String(settings.focusDepth);
    restore.hidden=!local?.hidden.length;restore.textContent=`Показать скрытые (${local?.hidden.length||0})`;
    legend.textContent=isLocal()?'Слои связей этого вида':'Слои связей';
    for(const input of layers.querySelectorAll('[data-layer]')){
      input.checked=enabled[input.dataset.layer]!==false;
      input.parentElement.lastChild.textContent=`${EDGE_TYPES[input.dataset.layer].label} (${view.edges.filter(edge=>edge.type===input.dataset.layer).length})`;
    }
    const label=settings.scope?`Ветвь — фильтр просмотра: ${view.nodes.filter(node=>node.type==='resource'&&!view.boundary.has(node.key)).length} ресурсов. Внешних объектов: ${view.boundaryCount}${settings.showBoundary?' (показаны)':' (скрыты)'}.`:`Объектов: ${view.nodes.length} из ${model.nodes.length}, видимых связей: ${view.edges.length}.`;
    live.textContent=label+(isLocal()?' Компактный вид. Расположение полного графа и область заявки не изменяются.':'');
    paintTree();paintScene();paintInspector();
  }
  function focusKey(kind,key) {
    svg.querySelector(`[data-${kind}-key="${CSS.escape(key)}"]`)?.focus({preventScroll:true});
  }
  function paintScene() {
    const focused=document.activeElement;
    const focus=svg.contains(focused)?{kind:focused.dataset.nodeKey?'node':'edge',key:focused.dataset.nodeKey||focused.dataset.edgeKey}:null;
    svg.replaceChildren();
    const defs=svgElement('defs');
    for (const [type,style] of Object.entries(EDGE_TYPES)) {
      const marker=svgElement('marker',{id:`graph-arrow-${type}`,viewBox:'0 0 10 10',refX:9,refY:5,markerWidth:9,markerHeight:9,orient:'auto-start-reverse'});
      marker.append(svgElement('path',{d:'M 0 1 L 9 5 L 0 9 Z',fill:style.color}));defs.append(marker);
    }
    svg.append(defs);
    const scene=svgElement('g',{'data-scene':''});svg.append(scene);
    for (const [index,edge] of view.edges.entries()) {
      const style=EDGE_TYPES[edge.type],geometry=edgeGeometry(edge,positions,index);
      const from=model.byKey.get(edge.from),to=model.byKey.get(edge.to);
      const group=svgElement('g',{'data-edge-key':edge.key,'data-edge-type':edge.type,class:'graph-edge',role:'button',tabindex:0,'aria-label':`${edge.label}: ${from.record.name} → ${to.record.name}`});
      const title=svgElement('title');title.textContent=`${edge.label}: ${from.record.name} → ${to.record.name}`;group.append(title);
      group.append(svgElement('path',{d:geometry.path,class:'graph-edge-line',stroke:style.color,'stroke-dasharray':style.dash,'marker-end':`url(#graph-arrow-${edge.type})`,'vector-effect':'non-scaling-stroke'}));
      group.append(svgElement('path',{d:geometry.path,class:'graph-edge-hit','vector-effect':'non-scaling-stroke'}));
      const label=svgElement('text',{x:geometry.label.x,y:geometry.label.y,class:'graph-edge-label','text-anchor':'middle'});label.textContent=short(edge.label,42);group.append(label);
      scene.append(group);
    }
    for (const node of view.nodes) {
      const point=positions[node.key],boundary=view.boundary.has(node.key);
      const group=svgElement('g',{'data-node-key':node.key,'data-node':node.record.id,'data-type':node.type,'data-boundary':String(boundary),transform:`translate(${point.x} ${point.y})`,class:`graph-node graph-node-${node.type}`,role:'button',tabindex:0,'aria-label':`${NODE_TYPES[node.type]}: ${node.record.name}${boundary?' · вне ветви':''}`});
      const title=svgElement('title');title.textContent=`${NODE_TYPES[node.type]}: ${node.record.name}${boundary?' · внешний объект':''}`;group.append(title);
      group.append(svgElement('rect',{width:NODE_WIDTH,height:NODE_HEIGHT,rx:node.type==='resource'?8:node.type==='group'?14:22,class:'graph-node-body'}));
      const icon=svgElement('text',{x:12,y:28,class:'graph-node-icon'});icon.textContent={resource:'Р',person:'Ч',group:'Г'}[node.type];group.append(icon);
      titleLines(node.record.name).forEach((text,index)=>{const line=svgElement('text',{x:36,y:27+index*18,class:'graph-node-title'});line.textContent=text;group.append(line);});
      const caption=svgElement('text',{x:12,y:70,class:'graph-node-caption'});
      caption.textContent=boundary?'Вне ветви · контекст связи':node.type==='resource'?(node.record.requestable?'Доступен для заявки':'Структурный ресурс'):NODE_TYPES[node.type];group.append(caption);scene.append(group);
    }
    transform();paintSelection();if(focus?.key)focusKey(focus.kind,focus.key);
  }
  function paintSelection() {
    const selected=settings.selected;
    for (const node of svg.querySelectorAll('[data-node-key]')) {
      const active=selected?.kind==='node'&&node.dataset.nodeKey===selected.key;
      const edge=selectedEdge(),related=edge&&(node.dataset.nodeKey===edge.from||node.dataset.nodeKey===edge.to);
      node.classList.toggle('selected',active||!!related);node.setAttribute('aria-pressed',String(active));
    }
    for (const group of svg.querySelectorAll('[data-edge-key]')) {
      const edge=model.edges.find(edge=>edge.key===group.dataset.edgeKey);
      const active=selected?.kind==='edge'&&edge.key===selected.key;
      const related=selected?.kind==='node'&&(edge.from===selected.key||edge.to===selected.key);
      group.classList.toggle('selected',active);group.classList.toggle('related',!!related);group.classList.toggle('dimmed',!!selected&&!active&&!related);
      group.setAttribute('aria-pressed',String(active));
    }
  }
  function paintTree() {
    const focused=document.activeElement;
    const focus=treePane.contains(focused)?focused.dataset.treeKey||focused.dataset.foldKey:null;
    const wasFold=!!focused?.dataset?.foldKey;
    if(settings.focusKey) {
      treePane.replaceChildren(make('h2','Объекты текущего вида'));
      treePane.append(make('p','Выберите объект, затем «Сфокусироваться на узле», чтобы перейти к его окружению.','hint'));
      for(const node of view.nodes){
        const choose=action(`${NODE_TYPES[node.type]} · ${node.record.name}`,()=>select('node',node.key,{centre:true}),'graph-related-link');
        choose.dataset.treeKey=node.key;choose.setAttribute('aria-pressed',String(settings.selected?.kind==='node'&&settings.selected.key===node.key));
        choose.title=node.type==='resource'?resourcePath(graph,node.record.id):node.record.id;treePane.append(choose);
      }
      if(focus)treePane.querySelector(`[data-tree-key="${CSS.escape(focus)}"]`)?.focus({preventScroll:true});
      return;
    }
    treePane.replaceChildren(make('h2','Дерево ресурсов'));
    treePane.append(make('p','Выбор узла, раскрытие дерева и просмотр ветви — отдельные действия.','hint'));
    const tree=resourceTree(graph),seen=new Set();
    const list=make('ul','','graph-resource-tree');treePane.append(list);
    function add(resource,parent,depth) {
      if (seen.has(resource.id)) return;seen.add(resource.id);
      const li=make('li'),row=make('div','','graph-tree-row');row.style.setProperty('--depth',depth);
      const children=tree.children.get(resource.id)||[],collapsed=settings.collapsed.includes(resource.id);
      const fold=action(collapsed?'▸':'▾',()=>{
        settings.collapsed=collapsed?settings.collapsed.filter(id=>id!==resource.id):[...settings.collapsed,resource.id];paintTree();persist();
      });fold.dataset.foldKey=resource.id;fold.setAttribute('aria-label',`${collapsed?'Развернуть':'Свернуть'}: ${resource.name}`);fold.disabled=!children.length;
      if (children.length) fold.setAttribute('aria-expanded',String(!collapsed));row.append(fold);
      const key=nodeKey('resource',resource.id),selected=settings.selected?.kind==='node'&&settings.selected.key===key;
      const choose=action(resource.name,()=>select('node',key));choose.classList.toggle('selected',selected);choose.setAttribute('aria-pressed',String(selected));choose.dataset.treeKey=resource.id;choose.title=resourcePath(graph,resource.id);row.append(choose);li.append(row);parent.append(li);
      if (!collapsed&&children.length) {const ul=make('ul');li.append(ul);for(const child of children)add(child,ul,depth+1);}
    }
    for (const resource of tree.roots) add(resource,list,0);
    for (const resource of tree.resources) if (!seen.has(resource.id)&&!resource.parent_id) add(resource,list,0);
    if (!tree.resources.length) treePane.append(make('p','Ресурсов пока нет.','hint'));
    if (focus) treePane.querySelector(`[data-${wasFold?'fold':'tree'}-key="${CSS.escape(focus)}"]`)?.focus({preventScroll:true});
  }
  function revealEdge(edge) {
    currentLayers()[edge.type]=true;layers.querySelector(`[data-layer="${edge.type}"]`).checked=true;
    if(settings.focusKey) {
      const local=localSettings();local.hidden=local.hidden.filter(key=>key!==edge.from&&key!==edge.to);
      settings.focusDepth=Math.max(1,settings.focusDepth);
      if(![edge.from,edge.to].includes(settings.focusKey)){changeFocus(edge.from);currentLayers()[edge.type]=true;}
    }
    if (!view.nodes.some(node=>node.key===edge.from)||!view.nodes.some(node=>node.key===edge.to)) {settings.showBoundary=true;boundaryInput.checked=true;}
    rebuild();select('edge',edge.key,{centre:true});
  }
  function paintInspector() {
    centreButton.disabled=!settings.selected;
    focus.disabled=!selectedNode();
    const wasChooserFocused=document.activeElement?.dataset?.objectChooser==='true';
    const positionOpen=inspector.querySelector('.graph-position')?.open;
    inspector.replaceChildren(make('h2','Объект и связи'));
    const label=make('label','Выбрать объект','graph-form-field'),choose=make('select');choose.dataset.objectChooser='true';label.append(choose);inspector.append(label);
    if(wasChooserFocused)choose.focus({preventScroll:true});
    choose.add(new Option('— выбрать —',''));
    for (const node of model.nodes) choose.add(new Option(`${NODE_TYPES[node.type]} · ${node.record.name} · ${node.record.id}`,node.key));
    choose.value=selectedNode()?.key||'';choose.onchange=()=>{if(choose.value)select('node',choose.value,{centre:true});};
    const node=selectedNode(),edge=selectedEdge();
    if (!node&&!edge) {inspector.append(make('p','Выберите узел или связь.','hint'));return;}
    if (edge) {
      inspector.append(make('h3',edge.label),make('p',`${model.byKey.get(edge.from).record.name} → ${model.byKey.get(edge.to).record.name}`));
      inspector.append(make('p',edge.type==='parent'?`Ресурс: ${edge.id}`:`ID связи: ${edge.id}`,'graph-uid'));
      const edit=action('Изменить связь',()=>openRelation(edge)),remove=action('Удалить связь',()=>onDelete(edge),'danger');edit.disabled=readOnly;remove.disabled=readOnly;inspector.append(edit,remove);
      return;
    }
    inspector.append(make('h3',node.record.name),make('p',`${NODE_TYPES[node.type]} · UID: ${node.record.id}`,'graph-uid'));
    inspector.append(action('Узел и его связи',()=>changeFocus(node.key),'action'));
    if (node.type==='resource') {
      inspector.append(make('p',resourcePath(graph,node.record.id),'graph-path'));
      const category=(graph.categories||[]).find(category=>category.id===node.record.category_id);
      inspector.append(make('p',`Категория: ${category?.name||node.record.category_id}. ${node.record.requestable?'Можно запрашивать доступ.':'Не доступен для заявки.'}`));
      inspector.append(action('Показать эту ветвь',()=>changeScope(node.record.id)));
    }
    if (settings.scope&&view.boundary.has(node.key)) inspector.append(make('p','Внешний объект — показан как контекст связи с ветвью.','hint'));
    const visible=view.nodes.some(item=>item.key===node.key);
    if(!visible)inspector.append(make('p','Объект вне текущего вида. Нажмите «Узел и его связи», чтобы открыть его компактное окружение.','hint'));
    const anchor=settings.focusKey||nodeKey('resource',settings.scope);
    if(isLocal()&&visible&&node.key!==anchor)inspector.append(action('Скрыть из вида',()=>{
      localSettings().hidden.push(node.key);settings.selected={kind:'node',key:anchor};onSelection('node',anchor);rebuild();fit();persist();
    }));
    const edit=action('Редактировать запись',()=>onEdit({resource:'resources',person:'people',group:'groups'}[node.type],node.record.id));edit.disabled=readOnly;inspector.append(edit);
    const coordinates=make('details','','graph-position');coordinates.open=!!positionOpen;coordinates.append(make('summary','Положение узла'));
    const form=make('form'),inputs={};
    const point=positions[node.key]||fullAutomatic[node.key];
    for (const axis of ['x','y']) {const label=make('label',axis.toUpperCase(),'graph-form-field'),input=make('input');input.type='number';input.required=true;input.step='1';input.min='-100000';input.max='100000';input.value=Math.round(point[axis]);input.disabled=!visible;input.dataset.coordinate=axis;label.append(input);form.append(label);inputs[axis]=input;}
    const apply=action('Переместить',()=>{});apply.type='submit';apply.disabled=!visible;form.append(apply);coordinates.append(form);inspector.append(coordinates);
    form.onsubmit=event=>{event.preventDefault();const point={x:Number(inputs.x.value),y:Number(inputs.y.value)};if(!validPosition(point))return;checkpoint();moveNode(node.key,point);persist('Положение сохранено в этом браузере. Отношения не изменены.');};
    inspector.append(make('p',isLocal()?'Перемещение и автораскладка относятся только к этому виду. Полный граф сохраняет свои координаты.':'Перемещение меняет расположение карточки. Родитель, назначения и маршруты остаются прежними.','hint'));
    const related=model.edges.filter(edge=>edge.from===node.key||edge.to===node.key);
    inspector.append(make('h3',`Связи (${related.length})`));
    if (!related.length) inspector.append(make('p','Связей пока нет.','hint'));
    for (const edge of related) {
      const text=`${edge.label}: ${model.byKey.get(edge.from).record.name} → ${model.byKey.get(edge.to).record.name}`;
      inspector.append(action(text,()=>revealEdge(edge),'graph-related-link'));
    }
  }
  function openRelation(edge=null) {
    dialog=editGraphRelation({graph,edge,selected:selectedNode(),onCommit:(type,values,previous)=>{
      currentLayers()[type]=true;persist();onCommit(type,values,previous);
    }});
  }
  function moveNode(key,point) {
    if (!validPosition(point)) return;
    positionSettings().positions[key]=point;positions[key]=point;camera.mode='manual';paintScene();
    for (const input of inspector.querySelectorAll('[data-coordinate]')) input.value=Math.round(point[input.dataset.coordinate]);
  }
  function localPoint(event) {const rect=svg.getBoundingClientRect();return {x:event.clientX-rect.left,y:event.clientY-rect.top};}
  function finishGesture(cancel=false) {
    if (!gesture) return;
    if (frame) {cancelAnimationFrame(frame);frame=null;}
    const previous=gesture;
    if (!cancel&&previous.moved&&previous.latest) {
      const {dx,dy}=previous.latest;
      if(previous.kind==='node')moveNode(previous.key,{x:previous.point.x+dx/camera.scale,y:previous.point.y+dy/camera.scale});
      else camera={...previous.camera,x:previous.camera.x+dx,y:previous.camera.y+dy,mode:'manual'};
      transform();
    }
    gesture=null;surface.classList.remove('panning','dragging');
    if (cancel) {
      if(previous.kind==='node'){positionSettings().positions=previous.positions;positions={...automatic,...positionSettings().positions};if(previous.checkpoint)currentUndo().pop();paintScene();}
      camera=previous.camera;transform();live.textContent='Перетаскивание отменено.';
    } else if(previous.moved) {
      persist(previous.kind==='node'?'Положение сохранено в этом браузере. Отношения не изменены.':'Обзор сохранён в этом браузере.');
    }
    if (previous.key) focusKey('node',previous.key);
    try {svg.releasePointerCapture(previous.pointerID);} catch { /* Capture can already be cancelled by the browser. */ }
  }
  svg.addEventListener('pointerdown',event=>{
    if (gesture) return;
    if (event.button!==0&&event.button!==1) return;
    const node=event.target.closest('[data-node-key]'),edge=event.target.closest('[data-edge-key]');
    if (edge&&event.button===0&&!event.altKey) {select('edge',edge.dataset.edgeKey);edge.focus({preventScroll:true});return;}
    const point=localPoint(event),key=node?.dataset.nodeKey;
    if(node&&event.button===0&&!event.altKey) {
      select('node',key);node.focus({preventScroll:true});
      gesture={kind:'node',key,start:point,point:{...positions[key]},positions:structuredClone(positionSettings().positions),camera:{...camera},pointerID:event.pointerId,moved:false,checkpoint:false};
    } else {svg.focus({preventScroll:true});gesture={kind:'pan',start:point,camera:{...camera},pointerID:event.pointerId,moved:false};}
    svg.setPointerCapture(event.pointerId);event.preventDefault();
  });
  svg.addEventListener('pointermove',event=>{
    if (!gesture||gesture.pointerID!==event.pointerId) return;
    const point=localPoint(event),dx=point.x-gesture.start.x,dy=point.y-gesture.start.y;
    if (!gesture.moved&&Math.hypot(dx,dy)<4) return;
    gesture.moved=true;
    gesture.latest={dx,dy};
    if(gesture.kind==='node'&&!gesture.checkpoint){checkpoint();gesture.checkpoint=true;}
    surface.classList.add(gesture.kind==='node'?'dragging':'panning');
    if(frame)cancelAnimationFrame(frame);
    frame=requestAnimationFrame(()=>{
      frame=null;if(!gesture)return;
      if(gesture.kind==='node')moveNode(gesture.key,{x:gesture.point.x+dx/camera.scale,y:gesture.point.y+dy/camera.scale});
      else {camera={...gesture.camera,x:gesture.camera.x+dx,y:gesture.camera.y+dy,mode:'manual'};transform();}
    });
  });
  svg.addEventListener('pointerup',event=>{if(gesture?.pointerID===event.pointerId)finishGesture();});
  svg.addEventListener('pointercancel',event=>{if(gesture?.pointerID===event.pointerId)finishGesture(true);});
  svg.addEventListener('lostpointercapture',()=>{if(gesture)finishGesture(true);});
  svg.addEventListener('wheel',event=>{event.preventDefault();if(!gesture)zoom(Math.exp(-Math.max(-150,Math.min(150,event.deltaY))*0.003),localPoint(event));},{passive:false});
  svg.addEventListener('keydown',event=>{
    if(event.key==='Escape'&&gesture){event.preventDefault();finishGesture(true);return;}
    if(gesture)return;
    const node=event.target.closest('[data-node-key]'),edge=event.target.closest('[data-edge-key]');
    if(event.key==='Enter'||event.key===' ') {
      if(node||edge){event.preventDefault();select(node?'node':'edge',node?.dataset.nodeKey||edge.dataset.edgeKey);}return;
    }
    const directions={ArrowLeft:[-1,0],ArrowRight:[1,0],ArrowUp:[0,-1],ArrowDown:[0,1]};
    if(directions[event.key]) {
      event.preventDefault();const [dx,dy]=directions[event.key];
      if(node){const key=node.dataset.nodeKey,point=positions[key],step=event.shiftKey?50:10;checkpoint();moveNode(key,{x:point.x+dx*step,y:point.y+dy*step});focusKey('node',key);persist('Положение сохранено в этом браузере.');}
      else setCamera({...camera,x:camera.x-dx*60,y:camera.y-dy*60,mode:'manual'});
    }
    if(['+','=','-','0'].includes(event.key)){event.preventDefault();if(event.key==='0')fit();else zoom(event.key==='-'?1/1.25:1.25);}
  });
  svg.addEventListener('focusin',event=>{
    const node=event.target.closest('[data-node-key]'),edge=event.target.closest('[data-edge-key]');
    if(node||edge) {
      const kind=node?'node':'edge',key=node?.dataset.nodeKey||edge.dataset.edgeKey;
      if(settings.selected?.key!==key||settings.selected?.kind!==kind)select(kind,key);
    }
  });
  function restoredCamera() {
    const saved=settings.cameras[viewKey()];
    if(!saved)return fittedCamera(sceneBounds(),width,height);
    return {...saved,x:saved.x+(width-(saved.viewportWidth||width))/2,y:saved.y+(height-(saved.viewportHeight||height))/2};
  }
  rebuild();
  const initialSize=surface.getBoundingClientRect();width=initialSize.width||width;height=initialSize.height||height;
  svg.setAttribute('viewBox',`0 0 ${width} ${height}`);camera=restoredCamera();
  const resize=new ResizeObserver(entries=>{
    if(disposed)return;
    const rect=entries[0].contentRect,oldWidth=width,oldHeight=height;
    width=rect.width;height=rect.height;
    svg.setAttribute('viewBox',`0 0 ${width} ${height}`);
    camera=camera.mode==='fit'?fittedCamera(sceneBounds(),width,height):{...camera,x:camera.x+(width-oldWidth)/2,y:camera.y+(height-oldHeight)/2};
    transform();schedulePersist();
  });resize.observe(surface);transform();undo.disabled=!currentUndo().length;
  if(revealSelection&&settings.selected)centreSelected();
  const pageLeave=()=>{finishGesture(true);persist();};
  window.addEventListener('pagehide',pageLeave);
  window.addEventListener('beforeunload',pageLeave);
  return {destroy(){disposed=true;finishGesture(true);clearTimeout(timer);if(frame)cancelAnimationFrame(frame);persist();resize.disconnect();dialog?.close();window.removeEventListener('pagehide',pageLeave);window.removeEventListener('beforeunload',pageLeave);}};
}
