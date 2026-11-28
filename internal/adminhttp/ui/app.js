import {mountResponsibility,resourceArea,can,categoryOptions,categoryLabel} from './responsibility-view.js';
import {mountResourceConsent} from './resource-consent.js';
import {assignedLayout,suggestedLayout,placementChoices,exceptionChoices,createResearchQueue} from './authoring-context.js';
import {configuredStages,commonPositionChoices,commonPhases,protectedLabel,protectedExclusions} from './common-requirements.js';
import {contextualSequence,routeContextInput,createRouteResearch} from './contextual-route-model.js';
import {mountContextualRoute} from './contextual-route-view.js';
import {mountCabinet,downloadJSON} from './cabinet-workspace.js';
import {mountProblemWorkspace} from './problem-workspace.js';
import {openBulkAssignments} from './bulk-assignments.js';
import {mountAreaUpdates} from './area-updates.js';
import {summaryLines,checkSummary} from './checks-model.js';
import {mountSharedScenarios} from './shared-scenarios.js';
import {compareScenarioExpectation,scenarioCompatibility} from './operator-model.js';
import {createRoleResearch,roleFingerprint,roleState} from './role-model.js';
import {mountRolePicker} from './role-picker.js';
import {mountRuleRecipes} from './rule-recipes.js';
import {requestCompatibility} from './research-model.js';
import {createReadCache} from './read-cache.js';
import {mountResourceScope,scopeSummary,scopeReason,scopeReasonLabels,scopeFacts} from './resource-scope.js';
import {workflowState,quickRequests,staleLabels} from './workflow-model.js';
import {potentialLayouts,positionReferences,insertSharedPosition} from './scheme-model.js';
import {mountImpactWorkspace} from './impact-workspace.js';
import {attributeChoices,conditionAttributeChoice,accessChoices,resourceChoices,conditionIssues,ownerContext,contextIDs,conditionFingerprint} from './policy-context.js';
import {availableAccessTypes, initialTestRequest, buildTestRequest, absenceValues, sameAbsenceValues} from './form-state.js';
import {mountGraphWorkspace} from './graph-workspace.js';
import {EDGE_TYPES,resourcePath,resourceTree,graphModel} from './graph-model.js';
import {editGraphRelation} from './graph-relations.js';
import {MAIN_SECTIONS,CATALOG_PAGES,RULE_PAGES,sectionFor,defaultPage,workspaceURL,parseWorkspaceURL,optionLabel,matchesRecord,possibleParents,usingSystems,hasCompleteOrder,setUsingOrder,moveUsingSystem,entityIssues,graphIssues} from './workspace-model.js';
import {reviewChanges,replacementOrigins,taskRole,conditionText,configuredTaskLabel,positionChoices} from './route-model.js';

let graphWorkspace = null, impactWorkspace=null;
let contextResearch=null;
let rolePickers=[];
let problemWorkspace=null;

let restoringRoute=true,routeRun=0,focusCounts={};
let draftEpoch=0,editGeneration=0,savePending=null,preparedRun=0,accountEpoch=0;

const $ = (s, root=document) => root.querySelector(s);
const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const id = prefix => {const bytes=new Uint8Array(8);crypto.getRandomValues(bytes);return `${prefix}-${[...bytes].map(x=>x.toString(16).padStart(2,'0')).join('')}`};
const clone = value => structuredClone(value);
const emptyGraph = () => ({format_version:1,policy_semantics_version:6,categories:[],resources:[],people:[],groups:[],roles:[],memberships:[],assignments:[],uses:[],replacements:[],replacement_templates:[],common_stages:[],layouts:[],policies:[]});
const sections = [
  ['home','Черновики'],['categories','Категории'],['resources','Ресурсы'],['people','Люди'],['groups','Группы'],['roles','Бизнес-роли'],
  ['memberships','Членство'],['assignments','Назначения'],['uses','Использование'],['replacements','Замены'],['replacement_templates','Шаблоны замен'],
  ['common_stages','Общие обязательные этапы'],['layouts','Схемы маршрута'],['policies','Политики'],['graph','Граф связей'],['review','Проверка и публикация'],['absences','Отсутствия']
];
const state = {session:null,sessionReady:false,cabinetPRID:'',cabinetEditingPR:null,impact:{},page:'home',draft:null,graph:null,dirty:false,selected:{},active:null,prepared:null,preview:null,previewGraphs:{},conflict:false,loading:false,notice:'',demo:false,
  testRevision:0,testRunID:0,testPending:false,testErrors:{},testChanged:false,testFailure:'',absPending:false,
  ruleContext:{resource:'',category:''},returnTo:null,
  lastPage:{catalog:'resources',rules:'policies'},search:{},categoryFilter:'',folded:new Set(),fieldSearch:{},validationVisible:false};
async function readAPI(path, options={}) {
  const actorEpoch=accountEpoch;
  const response = await fetch(path,{...options,headers:{'Content-Type':'application/json',...(state.session?.csrf_token?{'X-CSRF-Token':state.session.csrf_token}:{}),...(state.draft?.id?{'X-Workspace-Draft':state.draft.id}:{}),...options.headers}});
  let data; try { data = await response.json(); } catch { throw new Error(`HTTP ${response.status}: нет ответа JSON`); }
  if(actorEpoch!==accountEpoch)throw new Error("Учётная запись изменилась; перечитайте данные.");
  if (!response.ok) { const err = new Error(data.error || `HTTP ${response.status}`); err.status=response.status;err.data=data;if(response.status===401&&state.session?.user){state.session.user=null;render()}throw err; }
  return data;
}
const api=createReadCache(readAPI);
const send = (path,method,body,options={}) => api(path,{...options,method,body:JSON.stringify(body)});
const researchSend=createResearchQueue(send);
const roleResearch=createRoleResearch({getGraph:graph,identity:()=>[draftEpoch,state.draft?.id],send:researchSend});
const choiceResearch=createRouteResearch({send:researchSend,onChange:()=>{state.choiceDisplay?.();state.policyListDisplay?.();}});
const interactionResearch=createRouteResearch({send:researchSend,path:'/admin/policy-interactions',delay:650,onChange:()=>state.exceptionDisplay?.()});
const routeResearch=createRouteResearch({send:researchSend,onChange:()=>{state.routeContextDisplay?.();if(!routeResearch.snapshot.pending&&['layouts','policies'].includes(state.page))render();}});
function message(text,kind='info') { state.notice=text;state.noticeKind=kind;$('#notice').textContent=text;$('#notice').dataset.kind=kind; }
function clearMessage(){state.notice='';state.noticeKind='info';$('#notice').textContent='';}
function status(){
  for(const node of document.querySelectorAll('[data-draft-revision]'))if(state.draft)node.textContent=`${state.draft.id} · ревизия ${state.draft.revision}`;
  for(const control of document.querySelectorAll('[data-save-draft]')){control.disabled=!!savePending;control.textContent=savePending?'Сохранение…':control.dataset.saveLabel;}
  const context = state.page==='graph' && state.viewGraph
    ? `Опубликованная версия ${state.viewVersionID} · только просмотр`
    : state.draft ? `Черновик ${state.draft.id} · ревизия ${state.draft.revision}${state.dirty?' · не сохранено':''}` : 'Локальный MVP';
  $('#status').textContent = state.loading ? 'Загрузка…' : context;
}
function setBusy(value){state.loading=value;status()}
function guardLeave(){return !state.dirty || confirm('Есть несохранённые изменения. Уйти без сохранения?')}
window.addEventListener('beforeunload',event=>{if(state.dirty || absenceIsDirty()){event.preventDefault();event.returnValue='';}});
function currentRoute(){return {page:state.page,entity:state.selected[state.page]||'',draft:state.draft?.id||'',version:state.viewGraph?state.viewVersionID:'',prepared:state.prepared?.version_id||'',preview:state.preview?.id||'',impact:state.impact?.reportID||'',contextResource:state.ruleContext.resource,contextCategory:state.ruleContext.category,pr:state.cabinetPRID};}
function syncRoute(push=false){if(restoringRoute)return;const url=workspaceURL(currentRoute());if(location.hash!==url)history[push?'pushState':'replaceState'](null,'',url);}
function nav(page){page=state.lastPage[page]||defaultPage(page);if(state.page!==page&&page==='absences')state.absConfirmed=null;state.page=page;state.lastPage[sectionFor(page)]=page;clearMessage();syncRoute(true);render();}
function renderNav(){const navigation=$('#navigation');navigation.innerHTML='';for(const [key,label] of MAIN_SECTIONS){if(key==='cabinet'&&!state.session?.enabled)continue;if(key==='absences'&&state.session?.enabled&&(state.session.user?.role!=='admin'||state.authority?.config?.enabled&&!state.authority.chief))continue;const control=button(label,()=>nav(key));control.className=sectionFor(state.page)===key?'active':'';if(sectionFor(state.page)===key)control.setAttribute('aria-current','page');navigation.append(control);}}
function renderWorkspaceNavigation(root){
  const section=sectionFor(state.page);if(!['catalog','rules'].includes(section))return;
  const navigation=el('div','','workspace-tabs');navigation.setAttribute('role','navigation');navigation.setAttribute('aria-label',section==='catalog'?'Виды каталога':'Редакторы правил');
  const tabs=section==='catalog'?[['resources','Ресурсы'],['people','Люди'],['groups','Группы'],['categories','Справочники'],['graph','Граф связей']]:[['policies','Политики'],['layouts','Схемы маршрута'],['common_stages','Общие обязательные этапы'],['replacement_templates','Шаблоны замен']];
  for(const [key,label] of tabs){const control=button(label,()=>nav(key));const active=key==='categories'?['categories','roles'].includes(state.page):key===state.page;control.classList.toggle('selected',active);if(active)control.setAttribute('aria-current','page');navigation.append(control);}root.append(navigation);
  if(section==='catalog'){
    if(['categories','roles'].includes(state.page)){const dictionary=el('div','','workspace-subnav');dictionary.append(button('Категории',()=>nav('categories')),button('Бизнес-роли',()=>nav('roles')));root.append(dictionary);}
    const all=el('details','','workspace-all-relations');all.open=['memberships','assignments','uses','replacements'].includes(state.page);all.append(el('summary','Все связи каталога'));const links=el('div','','row');for(const page of ['assignments','uses','memberships','replacements'])links.append(button(titleOf(page),()=>nav(page)));all.append(links);root.append(all);
  }
}
function render(){
  if(!state.sessionReady){$('#content').textContent='Загрузка кабинета…';return}
  if(state.session?.enabled&&!state.session.user){renderLogin();return}
  renderAccount();
  const focus=captureFocus();problemWorkspace=null;for(const picker of rolePickers)picker.dispose();rolePickers=[];impactWorkspace?.destroy();impactWorkspace=null;graphWorkspace?.destroy();graphWorkspace=null;focusCounts={};renderNav();status();$('#notice').textContent=state.notice;$('#notice').dataset.kind=state.noticeKind||'info';
  const root=$('#content');root.innerHTML='';renderWorkspaceNavigation(root);const page=el('div');root.append(page);
  if(state.page==='responsibility')mountResponsibility(page,{state,api,send,el,button,field,select,check,render,message,esc});else if(state.page==='cabinet')mountCabinet(page,{api,send,user:state.session.user,authority:state.authority,prID:state.cabinetPRID,onSelect:selectPR,onEdit:editProposal,renderPreview:(root,p,graph,base_graph)=>renderPreview(root,p,{graph,base_graph}),confirm:confirmAction,message,render});else if(state.page==='home')renderHome(page);else if(state.page==='graph')renderGraph(page);else if(state.page==='review')renderReview(page);else if(state.page==='absences')renderAbsences(page);else renderEditor(page,state.page);
  if(state.draft&&!['home','graph','absences','cabinet','responsibility'].includes(state.page))renderWorkflow(page);syncRoute();restoreFocus(focus);
}
function renderWorkflow(root){
 if(state.session?.enabled){renderProposalWorkflow(root);return}
 const flow=workflowState(state),bar=el('section','','card operator-workflow');bar.setAttribute('aria-label','Путь изменения правил');bar.dataset.operatorWorkflow='true';
 const steps=['Сохранить черновик','Подготовить снимок','Проверить маршруты','Публикация'];
 const compact=['policies','layouts'].includes(state.page),explanation=compact?el('details',`<summary>Путь изменения · ${esc(steps[Math.min(flow.step,3)])}</summary>`):bar;
 if(compact){explanation.open=!!state.workflowOpen;explanation.querySelector('summary').onclick=()=>{state.workflowOpen=!explanation.open;};explanation.addEventListener('toggle',()=>{if(explanation.isConnected)state.workflowOpen=explanation.open;});bar.append(explanation);}
 const line=el('ol','','workflow-steps');for(const [index,label] of steps.entries()){const step=el('li',esc(label));step.classList.toggle('done',index<flow.step);step.classList.toggle('current',index===flow.step);line.append(step);}explanation.append(line);
 const text=state.dirty?'Есть несохранённые изменения. Действующие маршруты пока не изменились.':!flow.preparedCurrent?'Черновик сохранён. Следующий шаг — подготовить именно эту ревизию.':!flow.checked?'Снимок подготовлен. Исследуйте маршрут, затем выполните обязательную проверку.':flow.published?'Этот снимок опубликован. Новые изменения начинаются с черновика.':flow.stale?'Проверка устарела или её актуальность ещё не проверена. Обновите обязательный предпросмотр.':'Обязательные проверки пройдены. Просмотрите последствия и явно опубликуйте снимок.';
 explanation.append(el('p',esc(text),'hint'));
 if(state.dirty)bar.append(button('Сохранить черновик',saveDraft,'action'));else if(!flow.preparedCurrent)bar.append(button('Подготовить снимок',async()=>{await prepareDraft();nav('review')},'action'));else if(state.page!=='review')bar.append(button('Перейти к проверке и публикации',()=>nav('review'),'action'));
 root.prepend(bar);
}
function captureFocus(){const active=document.activeElement;return {page:$('#content').dataset.page,entity:$('#content').dataset.entity,key:active?.dataset.focusKey,label:active?.tagName==='BUTTON'?active.textContent:'',start:active?.selectionStart,end:active?.selectionEnd,scroll:window.scrollY};}
function restoreFocus(previous){
  const root=$('#content'),entity=state.selected[state.page]||'',same=previous.page===state.page&&previous.entity===entity;root.dataset.page=state.page;root.dataset.entity=entity;
  const target=state.focusNew?root.querySelector('[data-field="name"]'):same&&previous.key?[...root.querySelectorAll('[data-focus-key]')].find(element=>element.dataset.focusKey===previous.key):same&&previous.label?[...root.querySelectorAll('button')].find(element=>element.textContent===previous.label):null;
  if(target){target.focus({preventScroll:true});if(previous.start!=null&&target.type==='text')target.setSelectionRange(previous.start,previous.end);}
  else if(!same){const heading=root.querySelector('h1');if(heading){heading.tabIndex=-1;heading.focus({preventScroll:true});}window.scrollTo(0,0);}
  if(same)window.scrollTo(0,previous.scroll);state.focusNew=false;
}
function focusKey(control,label){const count=focusCounts[label]||0;focusCounts[label]=count+1;control.dataset.focusKey=`${label}:${count}`;}
function heading(title,description){return `<h1>${esc(title)}</h1><p class="lead">${esc(description)}</p>`}
function button(label,fn,kind='secondary'){const b=document.createElement('button');b.className=`action ${kind}`;b.textContent=label;b.onclick=fn;if(fn===saveDraft){b.dataset.saveDraft='';b.dataset.saveLabel=label;b.disabled=!!savePending;if(savePending)b.textContent='Сохранение…';}return b;}
function el(tag,html='',cls=''){const node=document.createElement(tag);node.className=cls;node.innerHTML=html;return node;}
function confirmAction(title, lines, confirmLabel) {
  return new Promise(resolve => {
    const dialog = el('dialog', '', 'confirmation');
    const headingID = id('confirmation');
    const titleNode = el('h2', esc(title));
    titleNode.id = headingID;
    dialog.setAttribute('aria-labelledby', headingID);
    dialog.append(titleNode);
    for (const line of lines) dialog.append(el('p', esc(line)));
    const actions = el('div', '', 'row confirmation-actions');
    const cancel = button('Отмена', () => dialog.close('cancel'));
    cancel.autofocus = true;
    actions.append(cancel, button(confirmLabel, () => dialog.close('confirm'), 'action'));
    dialog.append(actions);
    dialog.addEventListener('close', () => {
      const confirmed = dialog.returnValue === 'confirm';
      dialog.remove();
      resolve(confirmed);
    }, {once:true});
    document.body.append(dialog);
    dialog.showModal();
  });
}
function resetTestState({keepRequest=false}={}) {
  if(!keepRequest){state.testRequest=null;state.testVirtualIDs=[];state.testExpectation=null;state.testCompatibility={};}
  state.testResult = null;
  state.testErrors = {};
  state.testChanged = false;
  state.testFailure = '';
  state.testPending = false;
  state.testRevision++;
  state.testRunID++;
}
function usePrepared(data) {
  state.editorSourceStale=false;
  if (state.prepared?.version_id !== data.version_id) {
    const retained=!!state.testRequest;resetTestState({keepRequest:true});
    state.testCompatibility=retained?requestCompatibility(state.testRequest,state.testVirtualIDs||[],data.graph):{};
    state.testErrors={...state.testCompatibility};state.testChanged=retained;
  }
  if (state.preview && state.preview.candidate_version_id !== data.version_id) {
    state.preview = null;
    state.previewGraphs = {};
    state.reviewSourceRevision = null;
    localStorage.removeItem('previewID');
  }
  state.prepared = data;
  if(state.pendingProblemResource&&state.draft&&!state.dirty&&data.source?.draft_id===state.draft.id&&data.source?.draft_revision===state.draft.revision){selectProblemTest(state.pendingProblemResource);state.pendingProblemResource=null;}
  localStorage.setItem('preparedVersionId', data.version_id);
}
function resetDraftContext() {
 state.exampleDraft=null;state.exampleResults={};state.examplesRunning=false;state.exampleEditorOpen=false;state.sharedScenarios=null;state.areaUpdatesCache=null;
  state.resourceConsent={};state.resourceConsentOpen=null;
  routeResearch.clear();choiceResearch.clear();interactionResearch.clear();state.choiceDisplay=null;state.policyListDisplay=null;state.exceptionDisplay=null;state.routeViews={};state.routeContextDisplay=null;
  draftEpoch++;editGeneration=0;savePending=null;preparedRun++;
  roleResearch.clear();state.problemReport=null;state.problemSearch='';state.problemReturn=null;state.pendingProblemResource=null;state.roleReturn=null;state.roleReview=null;state.workflowOpen=false;state.contextOpen=false;state.sharedContextOpen={};state.recipeOpen={};state.diagnosticOrigin=null;state.researchDraft=null;
  state.viewGraph = null;
  state.viewVersionID = null;
  state.graphSelected = null;
  state.selected = {};
  state.conflict = false;
  state.validationVisible = false;
  state.ruleContext={resource:'',category:''};state.returnTo=null;contextResearch=null;
  state.search = {};state.categoryFilter='';state.folded=new Set();state.fieldSearch={};
  state.prepared = null;
 state.impact={};
  state.preview = null;
  state.previewGraphs = {};
  state.reviewSourceRevision = null;
  resetTestState();
  localStorage.removeItem('preparedVersionId');
  localStorage.removeItem('previewID');
}
function markDirty(){
  editGeneration++;state.dirty=true;state.conflict=false;
  state.testRevision++;if(state.testResult)state.testChanged=true;
  syncEditorResearch();updateTestFeedback();
  problemWorkspace?.sync();for(const picker of rolePickers)picker.sync();refreshRoleReviewStatus();
  if(contextResearch?.fingerprint!==conditionFingerprint(graph()))for(const node of document.querySelectorAll('.policy-context [data-context-status]'))node.textContent='Правила изменились. Обновите список; прежний результат не описывает текущие поля.';
  for(const node of document.querySelectorAll('.policy-scope [data-source]')){node.textContent='Область устарела: поля изменились. Повторите проверку.';delete node.dataset.source;}
  status();updateEditorFeedback();refreshChangeSummary();refreshWorkflow();
}

function graph(){return state.graph || emptyGraph()}
function names(collection){return graph()[collection]||[]}
function name(collection,value){return graphName(graph(),collection,value)}
function refs(collection,item){
  const g=graph(), hits=[]; const add=(text,items,pred)=>{for(const x of items||[])if(pred(x))hits.push(`${text}: ${x.name||x.id}`)};
  if(collection==='categories'){add('ресурс',g.resources,x=>x.category_id===item.id);for(const x of [...g.layouts,...g.policies])if(x.conditions?.some(c=>c.kind==='category_eq'&&c.value===item.id))hits.push(`условие: ${x.name}`)}
  if(collection==='resources'){for(const p of g.policies||[]){const scope=p.resource_scope;if(scope&&(scope.root_id===item.id||[...(scope.selected_resource_ids||[]),...(scope.excluded_resource_ids||[]),...(scope.excluded_subtree_ids||[])].includes(item.id)))hits.push(`область политики: ${p.name}`);}add('дочерний ресурс',g.resources,x=>x.parent_id===item.id);add('назначение',g.assignments,x=>x.resource_id===item.id);add('связь uses',g.uses,x=>x.consumer_id===item.id||x.provider_id===item.id);for(const x of [...g.layouts,...g.policies])if(x.conditions?.some(c=>c.kind==='resource_eq'&&c.value===item.id))hits.push(`условие: ${x.name}`)}
  if(collection==='people'){add('членство',g.memberships,x=>x.person_id===item.id);add('назначение',g.assignments,x=>x.subject_kind==='person'&&x.subject_id===item.id);add('замена',g.replacements,x=>x.person_id===item.id||x.replacement_person_id===item.id)}
  if(collection==='groups'){add('членство',g.memberships,x=>x.group_id===item.id);add('назначение',g.assignments,x=>x.subject_kind==='group'&&x.subject_id===item.id)}
  if(collection==='roles'){add('назначение',g.assignments,x=>x.role_id===item.id);for(const p of g.policies)if(p.tasks?.some(t=>t.role_id===item.id))hits.push(`правило: ${p.name}`)}
  if(collection==='replacement_templates'){for(const p of g.policies)if(p.tasks?.some(t=>t.replacement_template_id===item.id))hits.push(`правило: ${p.name}`)}
  if(collection==='common_stages'){for(const p of g.policies||[])if(p.tasks?.some(t=>t.position===item.id))hits.push(`задача политики: ${p.name}`);}
  if(collection==='layouts'){add('ресурс',g.resources,r=>r.layout_id===item.id||Object.values(r.access_layout_ids||{}).includes(item.id));add('предложение категории',g.categories,c=>c.default_layout_id===item.id);for(const x of g.layouts)if(x.replaces_layout_ids?.includes(item.id))hits.push(`ряд: ${x.name}`)}
  if(collection==='policies'){for(const p of g.policies)if(p.id!==item.id&&p.exclude_task_ids?.some(t=>item.tasks?.some(a=>a.id===t)))hits.push(`исключение: ${p.name}`)}
  return hits;
}
function deleteEntity(collection,item){if((collection==='common_stages'||collection==='policies'&&item.protected)&&!canEditCommon()){message('Защищённые требования изменяет администратор.');return;}const hits=refs(collection,item);if(hits.length){message(`Удаление невозможно: есть зависимости — ${hits.join('; ')}. Сначала измените связанные записи.`);return}if(!confirm(`Удалить «${item.name||item.id}»?`))return;const list=graph()[collection],index=list.indexOf(item);if(index>=0){list.splice(index,1);markDirty();state.selected[collection]=null;render()}}
async function loadDraft(draftID){if(!guardLeave())return;setBusy(true);try{const d=await api(`/admin/drafts/${encodeURIComponent(draftID)}`);state.draft=d;state.graph=clone(d.graph);state.dirty=false;state.cabinetEditingPR=JSON.parse(sessionStorage.getItem('editingPR:'+d.id)||'null');resetDraftContext();state.page='resources';clearMessage();syncRoute(true);render()}catch(err){message(err.message,'error')}finally{setBusy(false)}}
async function createDraft(fromActive=false,fromDemo=false){
 if(!guardLeave())return;setBusy(true);
 try{
  let source=emptyGraph(),baseID='';
  if(fromActive||state.session?.enabled){const a=await api('/admin/active/graph');baseID=a.active?.version_id||'';if(fromActive){if(!a.active)throw new Error('Нет опубликованной конфигурации');source=a.active.graph}}
  if(fromDemo)source=await api('/demo.json');
  if(state.session?.enabled&&baseID&&!fromActive&&!await confirmAction('Новая конфигурация вместо действующей',['Этот черновик начнётся с пустого графа или примера. При отправке PR отсутствующие записи будут предложены к удалению.','Для обычных изменений используйте «Создать из активной версии».'],'Создать черновик'))return;
  const d=await send('/admin/drafts','POST',{id:id('draft'),graph:source,...(state.session?.enabled?{base_version_id:baseID}:{})});
  state.draft=d;state.graph=clone(d.graph);state.dirty=false;state.cabinetEditingPR=null;resetDraftContext();state.page='categories';state.demo=fromDemo;syncRoute(true);render();message(fromDemo?'Создан личный черновик из выбранного примера.':'Личный черновик создан. Отправьте изменения отдельным PR.');
 }catch(err){message(err.message,'error')}finally{setBusy(false)}
}
async function saveDraft(){
  if(!state.draft||savePending)return;
  if(routeResearch.snapshot.pending)routeResearch.clear();
  state.validationVisible=true;
  const issues=state.authority?.config?.enabled&&!state.authority.chief?[]:graphIssues(state.graph);if(issues.length){showEditorIssues(issues);return;}
  const operation={epoch:draftEpoch,generation:editGeneration,draftID:state.draft.id,graph:clone(state.graph)};
  savePending=operation;status();clearMessage();
  try{
    const d=await send(`/admin/drafts/${encodeURIComponent(operation.draftID)}`,'PUT',{
      expected_revision:state.draft.revision,graph:operation.graph
    });
    if(operation.epoch!==draftEpoch||operation.draftID!==state.draft?.id)return;
    // The server saved the submitted graph. Edits made after submission remain
    // local, with the new server revision as their next CAS base.
    const changed=operation.generation!==editGeneration;
    state.draft=d;state.dirty=changed;state.conflict=false;state.validationVisible=changed;
    if(state.preview?.draft_id===d.id)state.reviewSourceRevision=d.revision;
    if(state.page==='graph')render();
    updateEditorFeedback();refreshChangeSummary();
    message(changed?`Сохранена ревизия ${d.revision}. Более поздние правки остаются в форме и ещё не сохранены.`:
      `Сохранено: ревизия ${d.revision}. Для публикации нужна новая подготовка и проверка.`);
  }catch(err){
    if(operation.epoch!==draftEpoch||operation.draftID!==state.draft?.id)return;
    if(err.status===409){state.conflict=true;message('Конфликт ревизии: сервер уже изменился. Ваши правки сохранены в этом окне. Перечитайте серверную версию или проверьте последствия полной перезаписи своим графом.');renderConflict();}
    else message(`Не сохранено: ${err.message}. Правки остаются в форме.`);
  }finally{
    if(savePending===operation){savePending=null;status();updateEditorFeedback();refreshWorkflow();syncEditorResearch();}
  }
}
function refreshWorkflow(){const old=document.querySelector('[data-operator-workflow]');if(old){const parent=old.parentNode;old.remove();renderWorkflow(parent);}}
function refreshChangeSummary(){
  for(const content of document.querySelectorAll('[data-graph-changes]')){
    const changes=replacementSummary(state.draft?.graph||emptyGraph(),graph());
    content.replaceChildren(el('p',changes.length?`Изменённых записей: ${changes.length}. Сохранится весь граф.`:'Нет несохранённых изменений.','hint'));
    for(const text of changes)content.append(el('p',esc(text)));
  }
}
function renderChangeSummary(parent){
  if(!state.draft)return;const details=el('details','<summary>Изменения всего черновика</summary>','graph-changes');
  const content=el('div');content.dataset.graphChanges='';details.append(content);parent.append(details);refreshChangeSummary();
}
function replacementSummary(serverGraph, localGraph) {
  const changes = [];
  const canonical = value => JSON.stringify(value, (_,item) => item && typeof item==='object' && !Array.isArray(item)
    ? Object.fromEntries(Object.keys(item).sort().map(key=>[key,item[key]])) : item);
  for (const [key,label] of sections) {
    if (!Array.isArray(serverGraph[key]) || !Array.isArray(localGraph[key])) continue;
    const local = new Map(localGraph[key].map(item=>[item.id,item]));
    for (const server of serverGraph[key]) {
      const item = local.get(server.id);
      if (!item) changes.push(`${label}: «${server.name||server.id}» — будет удалено из серверного графа.`);
      else if (canonical(server)!==canonical(item)) changes.push(`${label}: «${server.name||server.id}» — серверные данные будут заменены вашим вариантом.`);
    }
    const serverIDs = new Set(serverGraph[key].map(item=>item.id));
    for (const item of localGraph[key]) if (!serverIDs.has(item.id)) changes.push(`${label}: «${item.name||item.id}» — будет добавлено.`);
  }
  return changes;
}
function renderConflict() {
  if (!state.conflict) return;
  $('#draft-conflict')?.remove();
  const box = el('div','<strong>Разрешить конфликт</strong><p>Ваш граф не отправлен. Замена серверного графа не объединяет изменения двух окон.</p>','card');
  box.id = 'draft-conflict';
  box.append(button('Перечитать серверную версию',async()=>{
    const epoch=draftEpoch,draftID=state.draft.id,generation=editGeneration;
    if (!await confirmAction('Перечитать серверный граф?', ['Несохранённые правки этого окна будут заменены серверной версией.'], 'Перечитать граф')) return;
    try {
      const fresh = await api(`/admin/drafts/${encodeURIComponent(draftID)}`);
      if(epoch!==draftEpoch)return;if(generation!==editGeneration){message('Поля изменились во время чтения. Повторите подтверждение перед заменой локального графа.');return;}
      state.draft=fresh;state.graph=clone(fresh.graph);state.dirty=false;state.conflict=false;
      resetDraftContext();render();
      message('Открыта серверная ревизия.');
    } catch (err) {message(`Не удалось перечитать граф: ${err.message}. Ваши правки сохранены здесь.`);}
  }));
  box.append(button('Заменить серверный граф моим вариантом',async()=>{
    const epoch=draftEpoch,draftID=state.draft.id;
    try {
      const fresh = await api(`/admin/drafts/${encodeURIComponent(draftID)}`);
      if(epoch!==draftEpoch)return;
      const changes = replacementSummary(fresh.graph,state.graph);
      if (!await confirmAction('Подготовить полную перезапись графа?', [
        `Серверная ревизия: ${fresh.revision}. Следующее сохранение заменит её всем графом из этого окна. Автоматического слияния нет.`,
        ...(changes.length?changes:['Графы совпадают.']),
        'Сейчас данные сервера не меняются. После подтверждения проверьте свой вариант и нажмите «Сохранить весь граф».'
      ], 'Использовать новую ревизию')) return;
      if(epoch!==draftEpoch)return;state.draft=fresh;state.conflict=false;render();
      message(`Ревизия ${fresh.revision} выбрана для полной перезаписи. Сохранение ещё не выполнено.`);
    } catch (err) {message(err.message,'error');}
  }));
  $('#content').prepend(box);
}

async function renderHome(root){root.innerHTML=heading('Конфигурации','Черновики сохраняются отдельно от опубликованной версии. Подготовка и публикация выполняются позже.');mountAreaUpdates(root,{state,api});const actions=el('div','','card');if(!state.authority?.config?.enabled||state.authority.chief)actions.append(button('Создать пустой черновик',()=>createDraft(false,false),'action'));actions.append(button('Создать из активной версии',()=>createDraft(true,false)));if(!state.authority?.config?.enabled||state.authority.chief)actions.append(button('Создать из демонстрационного примера',()=>createDraft(false,true)));root.append(actions);if(!state.session?.enabled||state.session.user.role==='admin'&&(!state.authority?.config?.enabled||state.authority.chief))renderInventory(root);const active=el('div','<h2>Опубликованная конфигурация</h2><p class="muted">Загрузка…</p>','card');root.append(active);const draftBox=el('div','<h2>Черновики</h2><p class="muted">Загрузка…</p>','card');root.append(draftBox);try{const [a,d]=await Promise.all([api('/admin/active'),api('/admin/drafts')]);state.active=a.active;active.innerHTML=`<h2>Опубликованная конфигурация</h2><p>${a.active?`Версия <strong>${esc(a.active.version_id)}</strong>`:'Пока нет активной версии'}</p>`;if(a.active){active.append(button(state.authority?.config?.enabled&&!state.authority.chief?'Скачать видимую часть опубликованного графа (JSON)':'Скачать опубликованный граф (JSON)',async()=>{try{const x=await api('/admin/active/graph');downloadJSON(state.authority?.config?.enabled&&!state.authority.chief?{format_version:1,purpose:'scoped_graph_export',partial:true,version_id:x.active.version_id,graph:x.active.graph}:x.active.graph,x.active.version_id+'.json')}catch(e){message(e.message,'error')}}));}if(a.active)active.append(button('Посмотреть опубликованный граф',async()=>{try{const x=await api('/admin/active/graph');state.viewGraph=x.active.graph;state.viewVersionID=x.active.version_id;state.page='graph';syncRoute(true);render()}catch(err){message(err.message,'error')}}));draftBox.innerHTML='<h2>'+ (state.session?.enabled&&state.session.user.role!=='admin'?'Мои черновики':'Черновики')+'</h2>';if(!d.drafts.length)draftBox.append(el('div',state.authority?.config?.enabled&&!state.authority.chief?'Черновиков пока нет. Создайте личный черновик из активной версии.':'Черновиков пока нет. Создайте из активной версии, пустой или демонстрационный черновик.','empty'));for(const item of d.drafts){const row=el('div',`<strong>${esc(item.id)}</strong> <span class="badge">ревизия ${item.revision}</span><small class="muted"> ${esc(item.updated_at)}</small>`,'subcard');row.append(button('Открыть',()=>loadDraft(item.id)));draftBox.append(row)}}catch(err){message(err.message,'error')}}

function renderInventory(parent){
  const details=el('details','<summary>Учёт сохранённых версий и восстановления</summary>','card version-inventory');
  details.append(el('p','Только чтение метаданных каталога. Объём ниже — байты JSON снимков и обязательных результатов; он не включает диски OpenFGA, индексы БД и резервные копии. Автоматического удаления нет.','hint'));
  const content=el('div'),load=async(after='')=>{
    try{const data=await api('/admin/inventory'+(after?'?after='+encodeURIComponent(after):''));if(!content.isConnected)return;
      if(!after)content.replaceChildren(el('p',`Активная версия: ${esc(data.active_id||'нет')}. Версий: ${data.versions}, подготовленных: ${data.prepared}, обязательных предпросмотров: ${data.reviews}, ошибок подготовки: ${data.failures}. JSON снимков: ${data.snapshot_bytes} байт; результатов: ${data.review_bytes} байт.`));
      content.querySelector('[data-next-inventory]')?.remove();
      for(const item of data.items){const row=el('div','','subcard');row.append(el('strong',esc(item.id)),el('p',item.id===data.active_id?'Активная версия':item.state==='prepared'?'Подготовленный снимок / кандидат':'Зафиксирован, подготовка не завершена'),el('p',`Источник ${esc(item.draft_id||item.source_kind)} · ревизия ${item.draft_revision||'не указана'} · обязательных результатов ${item.reviews} · ошибок ${item.failures}`,'hint'));
        const technical=el('details',`<summary>Связь снимка с OpenFGA</summary><p>Store: ${esc(item.store_id||'не записан')} · model: ${esc(item.model_id||'не записана')}</p><p>JSON снимка: ${item.snapshot_bytes} байт</p>`);row.append(technical);
        if(item.last_failure)row.append(el('p',esc(item.last_failure),'field-error'));
        if(item.state==='prepared')row.append(button('Открыть снимок '+item.id,()=>{nav('review');loadPrepared(item.id);}));
        if(item.latest_review_id)row.append(button('Открыть последний предпросмотр '+item.id,()=>{nav('review');loadPreview(item.latest_review_id);}));content.append(row);}
      if(data.next_after){const next=button('Следующие 100 версий',()=>load(data.next_after));next.dataset.nextInventory='';content.append(next);}
    }catch(error){if(content.isConnected)content.append(el('p','Учёт не прочитан: '+esc(error.message),'field-error'));}
  };
  details.append(button('Обновить учёт версий',()=>load()),content);const help=el('a','Восстановление: ошибка подготовки оставляет активную версию прежней; повторяйте подготовку с новым ID.');help.href='/operator-guide.html#page-20';help.target='_blank';details.append(help);parent.append(details);
}

const titleOf=key=>sections.find(s=>s[0]===key)?.[1]||key;
function localOwner(){const c=state.authority?.config;if(!c?.enabled)return '';const resource=state.ruleContext?.resource||state.selected.resources;const area=resource?resourceArea(c,graph(),resource):'';return area&&can(c,state.session.user.id,area,'edit')?area:c.areas.find(a=>can(c,state.session.user.id,a.id,'edit'))?.id||'system';}
function makeEntity(key){const owner=localOwner();switch(key){
  case 'categories':return{id:id('cat'),name:'Новая категория',...(owner?{owner_area_id:owner,origin_area_id:owner}:{}),access_types:[],attributes:[]};
  case 'resources':return{id:id('res'),name:'Новый ресурс',category_id:'',...(owner?{owner_area_id:owner}:{}),parent_id:state.authority?.config?.areas?.find(a=>a.id===owner)?.root_id||'',requestable:false,attributes:{}};
  case 'people':case 'groups':case 'roles':return{id:id(key.slice(0,-1)),name:'Новое название',...(key==='groups'&&owner?{owner_area_id:owner}:{})};
  case 'memberships':return{id:id('member'),group_id:'',person_id:''};
  case 'assignments':return{id:id('assignment'),resource_id:'',role_id:'',subject_kind:'person',subject_id:''};
  case 'uses':return{id:id('uses'),consumer_id:'',provider_id:'',order:0};
  case 'replacements':return{id:id('replacement'),person_id:'',replacement_person_id:'',kind:'delegate'};
  case 'replacement_templates':return{id:id('template'),name:'Новый шаблон',kinds:['delegate']};
  case 'common_stages':return{id:id('common-stage'),name:'Новый общий этап',kind:'parallel',phase:'before_local'};
  case 'layouts':return{id:id('layout'),name:'Новая схема маршрута',...(owner?{owner_area_id:owner}:{}),conditions:[],positions:[{id:id('position'),kind:'parallel'}]};
  case 'policies':return{id:id('policy'),name:'Новая политика',...(owner?{owner_area_id:owner}:{}),conditions:[],tasks:[],exclude_task_ids:[]};
}}
function field(parent,label,value,change,{type='text',placeholder='',hint='',draft=true,key='',required=false}={}) {
  const wrap=el('div','','field'),caption=el('label',esc(label+(required||label==='Название'?' *':''))),input=document.createElement('input');
  input.type=type;input.value=value??'';input.placeholder=placeholder;input.setAttribute('aria-label',label);input.required=required||label==='Название';input.dataset.field=key||(label==='Название'?'name':'');focusKey(input,key||label);
  if(type==='number'){input.step='1';input.min=-Number.MAX_SAFE_INTEGER;input.max=Number.MAX_SAFE_INTEGER;}
  input.oninput=()=>{change(type==='number'?(/^-?\d+$/.test(input.value)&&Number.isSafeInteger(Number(input.value))?Number(input.value):NaN):input.value);if(draft)markDirty();refreshEntityLabels();};caption.append(input);wrap.append(caption);if(hint)wrap.append(el('small',esc(hint)));parent.append(wrap);return input;
}
function select(parent,label,value,options,change,{empty=false,draft=true,key='',sourceGraph=graph()}={}) {
  const wrap=el('div','','field'),caption=el('label',esc(label)),input=document.createElement('select');input.dataset.field=key;focusKey(input,key||label);
  const collection=Object.keys(sourceGraph).find(key=>Array.isArray(sourceGraph[key])&&(sourceGraph[key]===options||options.some(option=>sourceGraph[key].includes(option))));
  const choices=options.map(option=>({id:option.id??option.value,name:collection?optionLabel(sourceGraph,collection,option):option.name??option.label??option.id}));
  const fillOptions=query=>{
    const selected=input.options.length?input.value:String(value??'');input.replaceChildren();
    if(empty||!value)input.add(new Option(empty?'— не выбрано —':'— выберите —',''));
    for(const choice of choices)if(!query||`${choice.name} ${choice.id}`.toLocaleLowerCase('ru').includes(query.toLocaleLowerCase('ru'))||String(choice.id)===selected)input.add(new Option(choice.name,choice.id));
    if(selected&&!choices.some(choice=>String(choice.id)===selected))input.add(new Option(`Недоступная запись · ${selected}`,selected));
    input.value=selected;
  };
  fillOptions('');input.value=value??'';
  input.onchange=()=>{if(change(input.value)===false){input.value=value??'';return;}if(draft){markDirty();refreshEntityLabels();}};caption.append(input);wrap.append(caption);
  if(choices.length>8){const search=document.createElement('input');search.type='search';search.placeholder='Поиск по имени, пути или ID';search.setAttribute('aria-label',`Поиск: ${label}`);focusKey(search,'Поиск: '+label);search.value=state.fieldSearch[state.page+':'+(state.selected[state.page]||'')+':'+search.dataset.focusKey]||'';search.oninput=()=>{state.fieldSearch[state.page+':'+(state.selected[state.page]||'')+':'+search.dataset.focusKey]=search.value;fillOptions(search.value);};wrap.insertBefore(search,caption);if(search.value)fillOptions(search.value);}
  if(draft&&collection&&['categories','resources','people','groups','roles','replacement_templates'].includes(collection))wrap.append(button('Создать: '+titleOf(collection).toLowerCase(),()=>createFromPicker(collection,change)));
  parent.append(wrap);return input;
}
function check(parent,label,value,change,{draft=true}={}){const wrap=el('div','','check');const input=document.createElement('input');input.type='checkbox';input.checked=!!value;focusKey(input,label);input.onchange=()=>{change(input.checked);if(draft)markDirty();};const caption=el('label',esc(label));caption.prepend(input);wrap.append(caption);parent.append(wrap);return input;}
function multiple(parent,label,selected,options,change){parent.append(el('h3',esc(label)));if(!options.length)parent.append(el('p','Пока нет вариантов.','muted'));const set=new Set(selected);for(const item of options)check(parent,item.name,set.has(item.id),yes=>{yes?set.add(item.id):set.delete(item.id);change([...set]);});}
function identified(parent,item){const details=el('details',`<summary>Технические детали</summary><p>Устойчивый ID: <code>${esc(item.id)}</code></p><p class="hint">Сохраняется при переименовании и переносе.</p>`,'technical-details');parent.append(details);}

function createFromPicker(collection,onSelect){
  const item=makeEntity(collection),dialog=el('dialog','','confirmation');
  dialog.setAttribute('aria-label','Создать объект и вернуться');
  dialog.append(el('h2','Создать: '+esc(titleOf(collection))));
  field(dialog,'Название',item.name,value=>item.name=value,{draft:false});
  if(collection==='resources'){
    select(dialog,'Категория',item.category_id,names('categories'),value=>item.category_id=value,{draft:false});
    select(dialog,'Структурный родитель',item.parent_id,names('resources'),value=>item.parent_id=value,{draft:false,empty:true});
    dialog.append(el('p','Новый ресурс пока недоступен для заявок. После создания задайте атрибуты, ответственных и применимые виды доступа в его карточке.','hint'));
  }
  const feedback=el('p','','field-error');feedback.setAttribute('role','alert');dialog.append(feedback);
  const actions=el('div','','row');actions.append(button('Отмена',()=>dialog.close()),button('Создать и выбрать',()=>{
    const issues=entityIssues(graph(),collection,item);if(Object.keys(issues).length){feedback.textContent=Object.values(issues).join(' ');return;}
    if(collection==='resources'&&graph().policy_semantics_version>=6)item.layout_id=suggestedLayout(graph(),item.category_id);
    graph()[collection].push(item);dialog.close();onSelect(item.id);markDirty();render();message('Объект создан и выбран в черновике. Публикация не выполнена.');
  },'action'));dialog.append(actions);dialog.addEventListener('close',()=>dialog.remove(),{once:true});document.body.append(dialog);dialog.showModal();
}

function openRuleContext(collection,entityID){
  state.ruleContext={resource:collection==='resources'?entityID:'',category:collection==='categories'?entityID:''};state.contextMode=null;
  nav('policies');
}
function createContextPolicy(){
  const context=state.ruleContext,conditions=[];
  if(state.contextMode&&state.contextMode!=='general'&&!context.resource&&!context.category){message('Сначала выберите область просмотра.');return;}
  if(context.resource)conditions.push({kind:'resource_eq',value:context.resource});
  else if(context.category)conditions.push({kind:'category_eq',value:context.category});
  addEntity('policies',{conditions});
}
function createRuleDialog(position=null,context=state.ruleContext){
 const dialog=el('dialog','','confirmation');dialog.setAttribute('aria-label','Создать политику');dialog.append(el('h2','Где действует новая политика'));
 let mode=context.resource?'resource':context.category?'category':'',resource=context.resource||'',category=context.category||'';
 const area=el('div');select(dialog,'Область новой политики',mode,[{id:'resource',name:'Конкретный ресурс'},{id:'category',name:'Категория'},{id:'all',name:'Все ресурсы — намеренно широкое правило'}],value=>{mode=value;draw();},{draft:false});dialog.append(area);
 function draw(){area.replaceChildren();if(mode==='resource')select(area,'Ресурс новой политики',resource,names('resources').filter(r=>r.requestable),v=>resource=v,{draft:false});if(mode==='category')select(area,'Категория новой политики',category,names('categories'),v=>category=v,{draft:false});}
 const error=el('p','','field-error');error.setAttribute('role','alert');dialog.append(error,button('Отмена',()=>dialog.close()),button('Создать политику',()=>{if(!mode||mode==='resource'&&!resource||mode==='category'&&!category){error.textContent='Выберите область новой политики.';return;}const conditions=mode==='all'?[]:[{kind:mode==='resource'?'resource_eq':'category_eq',value:mode==='resource'?resource:category}];dialog.close();addEntity('policies',{conditions,...(position?{tasks:[{id:id('task'),position:position.id,source:position.kind==='reverse_uses_sequence'?'reverse_uses':'target',role_id:'',mode:'any_one'}]}:{})});},'action'));
 dialog.addEventListener('close',()=>dialog.remove(),{once:true});document.body.append(dialog);draw();dialog.showModal();
}

async function previewLayoutMigration(){
 const original=JSON.stringify(graph());try{
  const result=await researchSend('/admin/layout-migration','POST',{graph:JSON.parse(original)});
  if(original!==JSON.stringify(graph()))throw new Error('Черновик изменился; повторите предпросмотр перехода.');
  const details=[`Однозначных назначений по видам доступа: ${result.assigned}. Требуют выбора: ${result.choices.length}.`,`Схемы сохраняют этапы. Их условия выбора и замены удаляются в новой копии; условия политик сохраняются.`,`Изменяется только текущий черновик. Для публикации потребуется отдельный PR.`];
  for(const choice of result.choices.slice(0,12))details.push(name('resources',choice.resource_id)+' · '+choice.access_id+': '+choice.problem);
  if(!await confirmAction('Переход к назначенным схемам',details,'Применить к черновику'))return;
  if(original!==JSON.stringify(graph()))throw new Error('Черновик изменился; повторите предпросмотр перехода.');
  state.graph=result.graph;state.migrationChoices=result.choices;markDirty();render();message('Переход применён к черновику. Неназначенные варианты видны в карточках ресурсов. Публикация не выполнена.');
 }catch(error){message('Переход не выполнен: '+error.message,'error');}
}

function editLayoutAssignment(parent,resource,category){
 const box=ruleSection(parent,'Порядок согласования','У ресурса одна схема. Отдельный выбор по виду доступа явно заменяет её только для этого доступа.');box.dataset.layoutAssignment='';
 select(box,'Схема ресурса',resource.layout_id||'',names('layouts'),value=>{proposeLayoutAssignment(resource,'',value);return false;},{empty:true,key:'layout_id'});
 const current=names('layouts').find(l=>l.id===resource.layout_id);if(current)box.append(button('Открыть назначенную схему: '+current.name,()=>{state.returnTo={collection:'resources',id:resource.id};openEntity('layouts',current.id);}));
 if(!resource.layout_id)box.append(el('p','Основной порядок не назначен. Укажите его или назначьте схемы по видам доступа.','order-warning'));
 const overrides=el('details','<summary>Отдельный порядок по виду доступа</summary>');overrides.open=Object.keys(resource.access_layout_ids||{}).length>0;
 for(const access of availableAccessTypes(graph(),resource.id))select(overrides,access.name,resource.access_layout_ids?.[access.id]||'',names('layouts'),value=>{proposeLayoutAssignment(resource,access.id,value);return false;},{empty:true,key:'access-layout:'+access.id});box.append(overrides);
 box.append(button('Создать отдельный порядок для ресурса',()=>{const source=names('layouts').find(l=>l.id===resource.layout_id),layout={...makeEntity('layouts'),name:'Порядок · '+resource.name,owner_area_id:state.authority?.config?.enabled?resourceArea(state.authority.config,graph(),resource.id):undefined,positions:source?clone(source.positions):[{id:id('position'),kind:'parallel',name:'Дополнительные проверки'}]};graph().layouts.push(layout);resource.layout_id=layout.id;markDirty();state.returnTo={collection:'resources',id:resource.id};openEntity('layouts',layout.id);message('Отдельный порядок назначен в черновике. Существующие позиции сохранены; задачи остаются самостоятельными политиками.');}));
}

async function proposeLayoutAssignment(resource,accessID,layoutID){
 const original=JSON.stringify(graph()),next=clone(graph()),target=next.resources.find(r=>r.id===resource.id);
 if(accessID){target.access_layout_ids||={};if(layoutID)target.access_layout_ids[accessID]=layoutID;else delete target.access_layout_ids[accessID];}else{if(layoutID)target.layout_id=layoutID;else delete target.layout_id;}
 const problems=[];
 try{
  const accesses=accessID?[accessID]:availableAccessTypes(next,resource.id).map(a=>a.id);
  if(resource.requestable)for(const access of accesses){
   const selected=assignedLayout(next,resource.id,access);
   if(!selected){problems.push(access+': схема не назначена; маршрут не будет готов.');continue;}
   const result=await researchSend('/admin/policy-context','POST',{graph:next,resource_id:resource.id,access_id:access,layout_id:selected}),context=result.layouts.find(l=>l.layout_id===selected);
   if(!result.complete)problems.push(access+': исследование неполное; точная заявка требует проверки.');
   const positions=new Set(configuredStages(next,next.layouts.find(l=>l.id===selected)).map(p=>p.id));
   for(const item of context?.policies||[])if(item.status==='compatible')for(const task of next.policies.find(p=>p.id===item.policy_id)?.tasks||[])if(!positions.has(task.position))problems.push(access+': нет места — '+configuredTaskLabel(next.policies.find(p=>p.id===item.policy_id),task,next));
  }
  if(original!==JSON.stringify(graph()))throw new Error('Черновик изменился. Повторите выбор схемы.');
  if(!await confirmAction('Изменить порядок согласования',[name('resources',resource.id),...problems.length?problems:['Подходящие задачи сохраняют места. Условия политик и защищённые требования сохраняются.'],'Изменение будет сохранено только в черновике.'],'Назначить порядок'))return;
  if(original!==JSON.stringify(graph()))throw new Error('Черновик изменился. Повторите выбор схемы.');
  resource.layout_id=target.layout_id;resource.access_layout_ids=target.access_layout_ids;markDirty();render();message('Порядок назначен в черновике. Проверьте контрольные заявки перед отправкой PR.');
 }catch(error){message('Назначение не изменено: '+error.message,'error');}
}
function renderPolicyContext(parent){
  const context=state.ruleContext,box=el('details','<summary>Контекст ресурса и совместные правила</summary>','card policy-context');box.open=!!state.contextOpen;box.addEventListener('toggle',()=>{state.contextOpen=box.open;});box.setAttribute('aria-label','Контекст правил');
  box.append(el('h2','Правила в контексте ресурса'));
  const controls=el('div','','context-controls');
  const mode=state.contextMode||(context.resource?'resource':context.category?'category':'general');
  select(controls,'Область просмотра',mode,[{id:'resource',name:'Конкретный ресурс'},{id:'category',name:'Категория ресурсов'},{id:'general',name:'Весь каталог / общее правило'}],value=>{
    state.ruleContext={resource:'',category:''};state.contextMode=value;render();
  },{draft:false});
  const chosenMode=mode;
  if(chosenMode==='resource')select(controls,'Ресурс контекста',context.resource,names('resources'),value=>{state.ruleContext={resource:value,category:''};state.contextMode=null;render();},{draft:false});
  if(chosenMode==='category')select(controls,'Категория контекста',context.category,names('categories'),value=>{state.ruleContext={resource:'',category:value};state.contextMode=null;render();},{draft:false});
  box.append(controls,el('p','Область просмотра не меняет условия уже созданного правила. Охват потомков включается явно в области каждой политики.','hint'));
  box.append(button(context.resource?'Создать правило для этого ресурса':context.category?'Создать правило для этой категории':'Создать общее правило',createContextPolicy,'action'));
  const feedback=el('p','','hint');feedback.dataset.contextStatus='';feedback.setAttribute('role','status');box.append(feedback);
  const list=el('div','','context-policies');box.append(list);
  const source=JSON.stringify(graph()),contextKey=JSON.stringify(context);
  const display=()=>{
    if(!list.isConnected)return;
    list.replaceChildren();const fresh=contextResearch?.fingerprint===conditionFingerprint(graph())&&contextResearch?.contextKey===contextKey,result=fresh?contextResearch.result:null;
    feedback.textContent=contextResearch?.pending?'Исследуем условия правил…':result?`Потенциальные правила для ${result.inspected_pairs} пар ресурс/доступ${result.complete?'':' · исследование неполное'}. Срок и цель зависят от заявки; реальный маршрут нужно рассчитать.`:contextResearch?.error||'Список появится после исследования текущей области. Нажмите «Обновить влияющие правила».';
    const relevant=contextIDs(result),unknown=new Set(Object.keys(result?.invalid_conditions||{}));
    const candidates=names('policies').filter(policy=>result&&relevant.has(policy.id));
    const common=candidates.filter(p=>p.protected);if(common.length){const block=el('div','','protected-common');block.append(el('h3','Защищённые политики · область просмотра'),el('p','Показаны потенциальные требования в области просмотра. Срок, цель и явные исключения уточняет расчёт заявки.','hint'));for(const policy of common)block.append(button(policy.name,()=>openEntity('policies',policy.id)));list.append(block);}
    if(result?.complete&&!candidates.length)list.append(el('p','В текущей области нет потенциально действующих правил. Настройте явное правило; скрытого маршрута нет.','order-warning'));
    list.append(el('p',`Потенциальных правил: ${candidates.length}. Выбор правила — в едином списке редактора. Общие правила и исключения не отменяются автоматически.`,'hint'));
    if(unknown.size){const details=el('details',`<summary>Некорректные условия: ${unknown.size}</summary>`);for(const policy of names('policies').filter(p=>unknown.has(p.id)))details.append(button(policy.name,()=>openEntity('policies',policy.id)));list.append(details);}
    const candidateIDs=new Set(candidates.map(p=>p.id));
    for(const control of document.querySelectorAll('[data-list-id]'))control.dataset.contextMatch=result?(candidateIDs.has(control.dataset.listId)?'possible':'other'):'unknown';

  };
  state.contextDisplay=display;
  const refresh=async()=>{
    const research={source,contextKey,fingerprint:conditionFingerprint(graph()),pending:true,result:null,error:''};contextResearch=research;display();
    try{research.result=await researchSend('/admin/policy-context','POST',{graph:JSON.parse(source),resource_id:context.resource,category_id:context.category});}
    catch(error){research.error='Условия не исследованы: '+error.message;}
    finally{research.pending=false;if(contextResearch===research){state.contextDisplay?.();if(research.result&&research.fingerprint===conditionFingerprint(graph())&&JSON.stringify(state.ruleContext)===contextKey&&['policies','layouts'].includes(state.page))render();}}
  };
  box.append(button('Обновить влияющие правила',refresh));parent.append(box);display();
  // The contextual sequence owns automatic research. This optional static
  // library refresh is explicit, so both do not contend for the admin gate.
}
function recordSummary(collection,item){
  const g=graph(),label=optionLabel(g,collection,item);
  if(collection==='common_stages')return commonPhases.find(p=>p.id===item.phase)?.name||item.phase;
  if(collection==='policies')return `${item.protected?protectedLabel+' · ':''}${item.exception_reason?'Явное исключение · ':''}${item.conditions?.length||0} условий · ${item.tasks?.length||0} задач${item.exclude_task_ids?.length?' · '+item.exclude_task_ids.length+' исключений':''}`;
  if(collection==='layouts')return g.policy_semantics_version>=6?`${item.positions?.length||0} этапов · назначений: ${g.resources.filter(r=>r.layout_id===item.id||Object.values(r.access_layout_ids||{}).includes(item.id)).length}`:`${item.positions?.length||0} позиций · ${item.conditions?.length||0} условий`;
  if(collection==='uses')return item.order?`Порядок: ${item.order}`:'Порядок не задан';
  if(collection==='replacement_templates')return (item.kinds||[]).map(kind=>replaceKinds.find(choice=>choice.id===kind)?.name||kind).join(' → ');
  if(collection==='categories')return `${item.access_types?.length||0} видов доступа · ${item.attributes?.length||0} атрибутов`;
  if(label!==item.name)return label;
  if(collection==='resources')return `${graphName(g,'categories',item.category_id)}${item.requestable?' · доступ запрашивается':''}`;
  if(collection==='people')return `Назначений: ${(g.assignments||[]).filter(assignment=>assignment.subject_kind==='person'&&assignment.subject_id===item.id).length} · групп: ${(g.memberships||[]).filter(member=>member.person_id===item.id).length}`;
  if(collection==='groups')return `Участников: ${(g.memberships||[]).filter(member=>member.group_id===item.id).length}`;
  if(collection==='roles')return `Назначений: ${(g.assignments||[]).filter(assignment=>assignment.role_id===item.id).length}`;
  return label;
}
function openEntity(collection,entityID,diagnosticOrigin=''){state.diagnosticOrigin=diagnosticOrigin;state.selected[collection]=entityID;nav(collection);}
function addEntity(key,defaults={}){if(key==='policies'&&!Object.keys(defaults).length){createRuleDialog();return;}if(key==='common_stages'&&!canEditCommon()){message('Общие этапы изменяет администратор.');return;}if(key==='common_stages')graph().policy_semantics_version=Math.max(4,graph().policy_semantics_version||1);graph()[key]||=[];const item={...makeEntity(key),...defaults};if(key==='resources'&&state.authority?.config?.enabled&&item.parent_id)item.owner_area_id=resourceArea(state.authority.config,graph(),item.parent_id);if(key==='resources'&&graph().policy_semantics_version>=6)item.layout_id=suggestedLayout(graph(),item.category_id);graph()[key].push(item);state.selected[key]=item.id;state.focusNew=true;markDirty();nav(key);}
function renderEditor(root,key){
  root.innerHTML=heading(titleOf(key),'Настройте объект и его связи. Изменения остаются в черновике до проверки и публикации.');
  if(!state.draft){root.append(el('div','Сначала откройте или создайте черновик в разделе «Конфигурации».','empty'));return;}
  if(state.returnTo&&key===state.returnTo.collection)state.returnTo=null;

  const top=el('div',`<span data-draft-badge class="badge ${state.dirty?'warn':'good'}">${state.dirty?'Не сохранено':'Сохранено'}</span> <span data-draft-revision class="muted">${esc(state.draft.id)} · ревизия ${state.draft.revision}</span>`,'row between sticky');top.append(button('Сохранить весь граф',saveDraft,'action'));root.append(top);
  top.append(el('small','Сохраняются все изменения текущего черновика, включая другие карточки.','hint'));
  top.append(button('Проблемы согласования',()=>nav('review')));
  if(state.problemReturn)top.append(button('Вернуться к проблемам согласования',()=>{state.problemReturn=null;state.roleReturn=null;nav('review');}));
  if(['resources','assignments'].includes(key))top.append(button('Массовое назначение роли',()=>openBulkAssignments({getGraph:graph,identity:()=>draftEpoch+':'+state.draft?.id,makeID:id,onCommit:count=>{markDirty();render();message(`В черновик добавлено назначений: ${count}. Сохранение и публикация выполняются отдельно.`);}})));
  renderChangeSummary(root);
  if(state.diagnosticOrigin)root.append(el('p',esc(state.diagnosticOrigin),'order-warning'));
  if(state.roleReturn&&['resources','groups','roles'].includes(key))top.append(button('Вернуться к выбору согласующих',()=>{const back=state.roleReturn;state.roleReturn=null;openEntity('policies',back.policyID);}));
  if(state.roleReturn&&key==='resources')top.append(button('Назначить выбранную роль',()=>{const resource=graph().resources.find(r=>r.id===state.selected.resources);if(resource)openRelation('assignments',{type:'resource',record:resource},{resource_id:resource.id,role_id:state.roleReturn.roleID},['resource_id','role_id']);}));
  if(state.returnTo)top.append(button('Вернуться к настройке правила',()=>{const back=state.returnTo;state.returnTo=null;openEntity(back.collection,back.id);}));
  const layout=el('div','','editor'),left=el('aside','','card list'),right=el('section','','card entity-panel');left.setAttribute('aria-label',titleOf(key));
  left.append(el('h2',esc(titleOf(key))),button('Добавить',()=>addEntity(key)));if(key==='common_stages'&&!canEditCommon())left.lastChild.disabled=true;
  const input=document.createElement('input');input.type='search';input.value=state.search[key]||'';input.placeholder='Имя, путь или ID';input.setAttribute('aria-label','Поиск в списке');focusKey(input,'Поиск в списке');left.append(input);
  if(key==='policies'){
    select(left,'Уровень правила',state.policyLevel||'all',[{id:'all',name:'Все требования'},{id:'protected',name:'Защищённые общие требования'},{id:'local',name:'Локальные правила и исключения'}],value=>{state.policyLevel=value;drawList();},{draft:false});
    {const toggle=check(left,'Политики, совместимые с редактируемым правилом',state.onlyContextPolicies!==false,value=>{state.onlyContextPolicies=value;drawList();});toggle.onchange=()=>{state.onlyContextPolicies=toggle.checked;drawList();};}
  }
  if(key==='resources')select(left,'Фильтр категории',state.categoryFilter,names('categories'),value=>{state.categoryFilter=value;drawList();},{empty:true,draft:false});
  const count=el('p','','hint');count.setAttribute('role','status');left.append(count);const list=el('div','','entity-list');left.append(list);
  input.oninput=()=>{state.search[key]=input.value;drawList();};
  const items=names(key).filter(r=>!state.draft?.visibility?.opaque?.[key]?.includes(r.id));if(!state.selected[key]&&items[0])state.selected[key]=items[0].id;
  const item=items.find(record=>record.id===state.selected[key]);
  function drawList(){
    list.replaceChildren();
    const research=choiceResearch.snapshot.result;
    const contextual=key==='policies'&&item&&research?.selection?.policy_id===item.id
      ?new Set(research.layouts.flatMap(l=>l.policies).filter(p=>p.status==='compatible').map(p=>p.policy_id))
      :new Set();
    const matching=items.filter(record=>(key!=='policies'||((!state.policyLevel||state.policyLevel==='all'||(state.policyLevel==='protected')===!!record.protected)&&(state.onlyContextPolicies===false||record.id===item?.id||contextual.has(record.id))))&&matchesRecord(graph(),key,{...record,name:record.name||description(key,record)},input.value)&&(key!=='resources'||!state.categoryFilter||record.category_id===state.categoryFilter));
    count.textContent=`Найдено: ${matching.length} из ${items.length}`;
    const shown=new Set(matching.map(record=>record.id));
    if(key==='resources'&&(input.value||state.categoryFilter))for(const record of matching){let parent=record.parent_id;const visited=new Set();while(parent&&!visited.has(parent)){visited.add(parent);shown.add(parent);parent=items.find(record=>record.id===parent)?.parent_id;}}
    const addRow=(record,depth=0,children=false)=>{
      const row=el('div','','entity-list-row');row.style.setProperty('--depth',depth);
      if(key==='resources'){const fold=button(state.folded.has(record.id)?'▸':'▾',()=>{state.folded.has(record.id)?state.folded.delete(record.id):state.folded.add(record.id);drawList();});fold.setAttribute('aria-label',`Потомки: ${record.name}`);fold.setAttribute('aria-expanded',String(!state.folded.has(record.id)));fold.disabled=!children;fold.className='entity-fold';row.append(fold);}
      const control=document.createElement('button');control.dataset.listId=record.id;control.className=state.selected[key]===record.id?'selected':'';control.setAttribute('aria-pressed',String(state.selected[key]===record.id));control.innerHTML=`<strong>${esc(record.name||description(key,record))}</strong><small>${esc(recordSummary(key,record))}</small>`;
      if(key==='common_stages'||key==='policies'&&record.protected){control.classList.add('protected-common');control.prepend(el('span',key==='common_stages'?'Общий обязательный этап':protectedLabel,'protected-badge'));}
      control.onclick=()=>openEntity(key,record.id);row.append(control);list.append(row);
    };
    if(key==='resources'){const tree=resourceTree(graph());const visit=(record,depth)=>{const children=tree.children.get(record.id)||[];const opaque=state.draft?.visibility?.readonly?.resources?.includes(record.id);if(opaque){for(const child of children)visit(child,depth);return;}if(!shown.has(record.id))return;addRow(record,depth,children.length>0);if(input.value||state.categoryFilter||!state.folded.has(record.id))for(const child of children)visit(child,depth+1);};for(const resource of tree.roots)visit(resource,0);}
    else for(const record of matching)addRow(record);
    if(!matching.length)list.append(el('p',items.length?'Ничего не найдено. Измените поиск или фильтр.':'Записей пока нет. Добавьте первую.','hint'));
  }
  state.policyListDisplay=key==='policies'?drawList:null;drawList();
  if(item){
    right.dataset.entityForm=key;right.dataset.entityId=item.id;right.append(el('h2',esc(item.name||description(key,item)),'entity-title'));
    if(key==='resources'){renderResourceBreadcrumbs(right,item);const external=(state.draft?.visibility?.related_resources||[]).filter(r=>r.local_resource_id===item.id);if(external.length){const related=el('details','<summary>Связанные внешние системы</summary>');for(const r of external)related.append(el('p',esc(r.name)+' · '+esc(r.relation)));right.append(related);}}
    right.append(el('p','* — обязательное поле. Ссылки выбираются явно; сервер дополнительно проверит весь граф.','hint'));
    const fields=el('div','','entity-fields');renderEntity(fields,key,item);right.append(fields);
    const feedback=el('div','','entity-errors');feedback.id='entity-errors';feedback.setAttribute('role','alert');right.append(feedback);
    if(['resources','people','groups'].includes(key))renderRelated(right,key,item);
    if(['resources','categories'].includes(key)){const actions=el('div','','row');actions.append(button(key==='resources'?'Настроить правила этого ресурса':'Настроить правила этой категории',()=>openRuleContext(key,item.id)));right.append(actions);}
    identified(right,item);right.append(el('hr'),button('Удалить запись',()=>deleteEntity(key,item),'danger'));
 const ro=state.draft?.visibility?.readonly?.[key]?.includes(item.id);const c=state.authority?.config;const area=key==='resources'?resourceArea(c,graph(),item.id):c?.owners?.[key]?.[item.id]||item.owner_area_id||'system';if(c?.enabled&&!state.authority.chief&&(ro||!can(c,state.session.user.id,area,'edit')&&key!=='policies'&&key!=='assignments'&&key!=='uses')){right.prepend(el('p','Доступно только для просмотра. Изменения выполняет владелец области.','protected-notice'));for(const control of fields.querySelectorAll('input,select,textarea'))if(!control.closest('.resource-consent,.common-stage-preview'))control.disabled=true;right.querySelector('.danger').disabled=true;for(const control of fields.querySelectorAll('button'))if(!control.closest('.resource-consent,.common-stage-preview')&&!/^(Посмотреть|Открыть)/.test(control.textContent))control.disabled=true;for(const control of right.querySelectorAll('.object-relations button'))if(/^(Добавить|Назначить|Изменить|Удалить)/.test(control.textContent))control.disabled=true;}
    if(key==='common_stages'||key==='policies'&&item.protected){
      right.classList.add('protected-common');right.prepend(el('p',key==='common_stages'?'Общий обязательный этап':protectedLabel,'protected-badge'));
      if(!canEditCommon()){right.append(el('p','Защищённые требования изменяет главный администратор. Для отступления создайте отдельную политику исключения с причиной и областью.','hint'));for(const control of right.querySelectorAll('input,select,textarea,button'))if(!control.closest('.contextual-route,.common-stage-preview'))control.disabled=true;}
    }
  }else right.append(el('div',state.selected[key]?'Объект по этому адресу не найден в открытом черновике. Выберите запись слева.':'Выберите запись слева или добавьте новую.','empty'));
  layout.append(left,right);root.append(layout);
  if(['policies','layouts'].includes(key)){const summary=root.querySelector('.graph-changes');root.append(top);if(summary)root.append(summary);renderPolicyContext(root);}
  updateEditorFeedback();if(state.conflict)renderConflict();
}
function refreshEntityLabels(){const panel=$('[data-entity-form]');if(!panel)return;const key=panel.dataset.entityForm,item=names(key).find(record=>record.id===panel.dataset.entityId);if(!item)return;$('.entity-title',panel).textContent=item.name||description(key,item);const control=[...document.querySelectorAll('[data-list-id]')].find(control=>control.dataset.listId===item.id);if(control){$('strong',control).textContent=item.name||description(key,item);$('small',control).textContent=recordSummary(key,item);}}
function updateEditorFeedback(){
  const panel=$('[data-entity-form]');if(!panel)return;const key=panel.dataset.entityForm,item=names(key).find(record=>record.id===panel.dataset.entityId);if(!item)return;
  for(const badge of document.querySelectorAll('[data-draft-badge]')){badge.textContent=state.dirty?'Не сохранено':'Сохранено';badge.className='badge '+(state.dirty?'warn':'good');}
  if(['policies','layouts'].includes(key))for(const summary of panel.querySelectorAll('.policy-description'))summary.textContent=item.conditions?.length?item.conditions.map(c=>conditionText(c,graph())).join(' И '):'Общее правило: все допустимые заявки';
  if(['policies','layouts'].includes(key)){
    const local=conditionIssues(graph(),item);
    for(const row of panel.querySelectorAll('[data-condition-index]')){const index=row.dataset.conditionIndex,problem=local['condition:'+index]||'',warning=row.querySelector('[data-condition-error]');warning.textContent=problem;warning.hidden=!problem;
      for(const control of row.querySelectorAll('input:not([type=search]),select')){control.setAttribute('aria-invalid',String(!!problem));if(problem)control.setAttribute('aria-describedby',warning.id);else control.removeAttribute('aria-describedby');}
    }
  }
  const issues=state.validationVisible||['policies','layouts'].includes(key)?entityIssues(graph(),key,item):{};const feedback=$('#entity-errors');if(feedback)feedback.textContent=Object.values(issues).join(' ');
  for(const control of panel.querySelectorAll('[data-field]')){if(control.closest('[data-condition-index]'))continue;const issue=issues[control.dataset.field]||(issues.relation&&control.tagName==='SELECT'&&!control.value?issues.relation:'');control.setAttribute('aria-invalid',String(!!issue));if(issue)control.setAttribute('aria-describedby','entity-errors');else control.removeAttribute('aria-describedby');}
}
function showEditorIssues(issues){
  state.validationVisible=true;const first=issues[0];state.selected[first.collection]=first.id;state.page=first.collection;syncRoute(true);render();
  $('#editor-validation')?.remove();const box=el('div','<strong>Проверьте поля перед сохранением</strong>','card validation-summary');box.id='editor-validation';box.setAttribute('role','alert');
  for(const issue of issues){const record=names(issue.collection).find(record=>record.id===issue.id);box.append(button(`${titleOf(issue.collection)} · ${record?optionLabel(graph(),issue.collection,record):issue.id}: ${issue.message}`,()=>openEntity(issue.collection,issue.id)));}$('#content').prepend(box);
  $('[aria-invalid="true"]')?.focus();
}
function description(key,item){switch(key){case 'memberships':return `${name('people',item.person_id)} → ${name('groups',item.group_id)}`;case 'assignments':return `${item.subject_kind==='person'?name('people',item.subject_id):name('groups',item.subject_id)} → ${name('roles',item.role_id)} · ${name('resources',item.resource_id)}`;case 'uses':return `${name('resources',item.consumer_id)} → ${name('resources',item.provider_id)}`;case 'replacements':return `${name('people',item.person_id)} → ${name('people',item.replacement_person_id)}`;default:return item.id}}
function renderResourceBreadcrumbs(parent,resource){
  const chain=[],seen=new Set();let current=resource;while(current&&!seen.has(current.id)){chain.unshift(current);seen.add(current.id);current=names('resources').find(item=>item.id===current.parent_id);}
  const path=el('div','','resource-breadcrumbs');path.setAttribute('aria-label','Путь ресурса');for(const [index,item] of chain.entries()){if(index)path.append(document.createTextNode(' → '));if(item.id===resource.id)path.append(el('span',esc(item.name)));else path.append(button(item.name,()=>openEntity('resources',item.id)));}parent.append(path);
}
function applyRelation(type,values,edge){
  const g=graph();if(type==='parent'){const resource=g.resources.find(resource=>resource.id===values.resource_id);if(values.parent_id)resource.parent_id=values.parent_id;else delete resource.parent_id;}
  else if(edge)Object.assign(edge.record,values);else(g[type]||=[]).push({id:id(type),...values});
  markDirty();render();message(`${EDGE_TYPES[type].label}: изменение в черновике. Сохраните граф, затем подготовьте и проверьте новую версию.`);
}
async function removeRelation(edge){
  if(!await confirmAction('Удалить связь из черновика?',[edge.label,'Удаляется только эта связь; объекты остаются. Рабочий маршрут изменится только после проверки и публикации.'],'Удалить связь'))return;
  if(edge.type==='parent')delete edge.record.parent_id;else{const index=graph()[edge.type].indexOf(edge.record);if(index>=0)graph()[edge.type].splice(index,1);}
  markDirty();render();message('Связь удалена из черновика. Опубликованная конфигурация не изменена.');
}
function openRelation(type,selected,defaults={},fixedFields=[],edge=null){
  editGraphRelation({graph:graph(),type,selected,defaults,fixedFields,edge,onCommit:applyRelation});
}
function showInGraph(collection,record){state.selected.graph=`${{resources:'resource',people:'person',groups:'group'}[collection]}:${record.id}`;state.viewGraph=null;state.viewVersionID=null;state.graphReveal=true;state.graphFocus=true;nav('graph');}
function renderRelated(parent,collection,record){
  const type={resources:'resource',people:'person',groups:'group'}[collection],key=`${type}:${record.id}`,model=graphModel(graph()),selected=model.byKey.get(key);
  const related=el('section','','object-relations');related.setAttribute('aria-label','Связи объекта');related.append(el('h3','Связи объекта'));
  const actions=el('div','','row');actions.append(button('Показать на графе',()=>showInGraph(collection,record)));
  if(collection==='resources')actions.append(button('Добавить дочерний ресурс',()=>addEntity('resources',{parent_id:record.id,category_id:record.category_id})));
  related.append(actions);
  const rowFor=(edge,otherKey)=>{
    const row=el('div','','context-relation-row'),other=model.byKey.get(otherKey),otherCollection={resource:'resources',person:'people',group:'groups'}[other?.type];
    const description=el('div');description.append(el('span',esc(edge.label),'hint'));if(other)description.append(button(optionLabel(graph(),otherCollection,other.record),()=>openEntity(otherCollection,other.record.id),'secondary'));row.append(description);
    const controls=el('div','','row');const edit=button('Изменить',()=>openRelation(edge.type,selected,{},[],edge));edit.setAttribute('aria-label',`Изменить: ${edge.label} · ${other?.record.name||''}`);
    const remove=button('Удалить',()=>removeRelation(edge),'danger');remove.setAttribute('aria-label',`Удалить: ${edge.label} · ${other?.record.name||''}`);controls.append(edit,remove);row.append(controls);return row;
  };
  const block=(title,edgeType,label,defaults={},fixed=[])=>{
    const section=el('section','','context-block');section.append(el('h3',esc(title)));const edges=model.edges.filter(edge=>edge.type===edgeType&&(edge.from===key||edge.to===key));for(const edge of edges)section.append(rowFor(edge,edge.from===key?edge.to:edge.from));if(!edges.length)section.append(el('p','Связей пока нет.','hint'));section.append(button(label,()=>openRelation(edgeType,selected,defaults,fixed)));related.append(section);
  };
  if(collection==='resources'){
    block('Ответственные','assignments','Назначить ответственного',{resource_id:record.id},['resource_id']);
    const section=el('section','','context-block');section.dataset.usingOrder='';section.append(el('h3','Использующие системы'));
    const uses=usingSystems(graph(),record.id),complete=hasCompleteOrder(uses);
    section.append(el('p','Если политика согласует несколько использующих систем, нужен полный порядок. ↑/↓ задают порядок всему показанному списку.','hint'));
    if(uses.length){section.append(el('p',complete?'Полный порядок задан.':'Порядок не задан полностью: согласование нескольких систем может остаться неразрешённым.',complete?'hint':'order-warning'));for(const [index,use] of uses.entries()){
      const edge=model.edges.find(edge=>edge.type==='uses'&&edge.id===use.id),row=rowFor(edge,edge.from);row.dataset.useId=use.id;
      row.prepend(el('strong',complete?String(use.order):use.order?`Позиция ${use.order}`:'Без позиции','order-position'));
      const up=button('↑',()=>{moveUsingSystem(graph(),record.id,use.id,-1);markDirty();render();});up.setAttribute('aria-label',`Выше: ${name('resources',use.consumer_id)}`);up.disabled=index===0;
      const down=button('↓',()=>{moveUsingSystem(graph(),record.id,use.id,1);markDirty();render();});down.setAttribute('aria-label',`Ниже: ${name('resources',use.consumer_id)}`);down.disabled=index===uses.length-1;row.append(up,down);section.append(row);
    }if(!complete)section.append(button('Задать порядок по этому списку',()=>{setUsingOrder(uses);markDirty();render();}));}else section.append(el('p','Использующих систем пока нет.','hint'));
    section.append(button('Добавить использующую систему',()=>openRelation('uses',selected,{provider_id:record.id,consumer_id:''},['provider_id'])));related.append(section);
    const outgoing=el('section','','context-block');outgoing.append(el('h3','Этот ресурс использует'));for(const edge of model.edges.filter(edge=>edge.type==='uses'&&edge.from===key))outgoing.append(rowFor(edge,edge.to));outgoing.append(button('Добавить используемый ресурс',()=>openRelation('uses',selected,{consumer_id:record.id,provider_id:''},['consumer_id'])));related.append(outgoing);
    const scopePolicies=names('policies').filter(policy=>policy.resource_scope&&scopeReason(graph(),policy.resource_scope,record.id)!=='outside_root');
    if(scopePolicies.length){related.append(el('h3','Политики с областью в этой ветви'),el('p','Область определяет возможное применение. Дополнительные условия и готовность маршрута проверяются отдельно.','hint'));for(const policy of scopePolicies){const reason=scopeReason(graph(),policy.resource_scope,record.id),row=el('div','','row');row.append(button(policy.name,()=>openEntity('policies',policy.id)),el('span',esc(reason?scopeReasonLabels[reason]:'Входит в область'),'badge'));related.append(row);}}
    const policies=names('policies').filter(policy=>policy.conditions?.some(condition=>condition.kind==='resource_eq'&&condition.value===record.id));if(policies.length){related.append(el('h3','Политики с явным условием на этот ресурс'));for(const policy of policies)related.append(button(policy.name,()=>openEntity('policies',policy.id)));}
  }
  if(collection==='people'){
    block('Группы','memberships','Добавить в группу',{person_id:record.id,group_id:''},['person_id']);
    block('Назначения','assignments','Назначить роль на ресурсе',{subject_kind:'person',subject_id:record.id,resource_id:''},['subject_kind','subject_id']);
    block('Связи замены','replacements','Добавить заместителя',{person_id:record.id,replacement_person_id:''},['person_id']);
  }
  if(collection==='groups'){
    block('Участники','memberships','Добавить участника',{group_id:record.id,person_id:''},['group_id']);
    block('Назначения','assignments','Назначить роль на ресурсе',{subject_kind:'group',subject_id:record.id,resource_id:''},['subject_kind','subject_id']);
  }
  parent.append(related);
}
const replaceKinds=[{id:'delegate',name:'Персональный заместитель'},{id:'manager',name:'Руководитель'},{id:'peer',name:'Сопоставимая роль'}];
const positionKinds=[{id:'parallel',name:'Параллельные задачи'},{id:'reverse_uses_sequence',name:'Использующие системы по порядку'}];
function renderEntity(parent,key,item){
  if(['categories','resources','people','groups','roles','replacement_templates','layouts','policies','common_stages'].includes(key))field(parent,'Название',item.name,v=>item.name=v,{key:'name'});
  if(key==='categories')return editCategory(parent,item);
  if(key==='resources')return editResource(parent,item);
  if(key==='memberships'){select(parent,'Группа',item.group_id,names('groups'),v=>item.group_id=v);select(parent,'Человек',item.person_id,names('people'),v=>item.person_id=v);return}
  if(key==='assignments'){select(parent,'Ресурс',item.resource_id,names('resources'),v=>item.resource_id=v);select(parent,'Роль',item.role_id,names('roles'),v=>item.role_id=v);select(parent,'Кого назначить',item.subject_kind,[{id:'person',name:'Человека'},{id:'group',name:'Группу'}],v=>{item.subject_kind=v;item.subject_id='';render()});select(parent,'Человек или группа',item.subject_id,names(item.subject_kind==='person'?'people':'groups'),v=>item.subject_id=v);return}
  if(key==='uses'){select(parent,'Использующий ресурс',item.consumer_id,names('resources'),v=>item.consumer_id=v);select(parent,'Используемый ресурс',item.provider_id,names('resources'),v=>item.provider_id=v);field(parent,'Порядок среди использующих систем (0 — не задан)',item.order||0,v=>item.order=v,{type:'number',key:'relation'});return}
  if(key==='replacements'){select(parent,'Отсутствующий человек',item.person_id,names('people'),v=>item.person_id=v);select(parent,'Замещающий человек',item.replacement_person_id,names('people'),v=>item.replacement_person_id=v);select(parent,'Тип связи',item.kind,replaceKinds,v=>item.kind=v);return}
  if(key==='replacement_templates')return editTemplate(parent,item);
  if(key==='common_stages')return editCommonStage(parent,item);
  if(key==='layouts')return editLayout(parent,item);
  if(key==='policies')return editPolicy(parent,item);
}
function editDisplayDictionary(parent,values,onCreate=()=>{},{technicalCodes=false}={}){
 parent.append(el('p','Код остаётся значением заявки/атрибута. Название показывается при выборе. Допустимость значений вне списка задаёт способ ввода атрибута.','hint'));
 for(const [index,value] of values.entries()){const row=el('div','','subcard');const code=technicalCodes?el('details','<summary>Технический код значения</summary>'):row;field(code,'Код значения',value.id,v=>value.id=v);if(technicalCodes)row.append(code);field(row,'Название значения',value.name,v=>value.name=v);row.append(button('Удалить название',()=>{values.splice(index,1);markDirty();render()},'danger'));parent.append(row);}
 parent.append(button('Добавить название значения',()=>{values.push({id:technicalCodes?id('value'):'',name:''});onCreate(values);markDirty();render()}));
}
function editCategory(parent,item){if(state.authority?.config?.enabled){parent.append(el('p',esc(categoryLabel(state.authority,item)),'source-label'),el('p','Создана в области: '+esc(item.origin_area_id?(state.authority.config.areas.find(a=>a.id===item.origin_area_id)?.name||state.authority.owner_labels?.[item.origin_area_id]||'Внешняя область'):'до разделения областей'),'hint'));if(!state.draft?.graph.categories.some(c=>c.id===item.id)){select(parent,'Владелец новой категории',item.owner_area_id||'',state.authority.config.areas.filter(a=>state.authority.chief||can(state.authority.config,state.session.user.id,a.id,'edit')),v=>{item.owner_area_id=v;item.origin_area_id=v;},{empty:true});parent.append(el('p','Новую категорию дополнительно рассматривает главный администратор: он проверяет обязательные требования, чтобы сменой категории нельзя было обойти согласования.','protected-notice'));}}if(graph().policy_semantics_version>=6){select(parent,'Предлагаемая схема для новых ресурсов',item.default_layout_id||'',names('layouts'),v=>{if(v)item.default_layout_id=v;else delete item.default_layout_id;},{empty:true});parent.append(el('p','Предложение копируется при создании ресурса. Изменение справочника не меняет уже назначенный порядок.','hint'));}const purposes=el('details','<summary>Названия целей заявки — общий справочник</summary>');editDisplayDictionary(purposes,graph().purpose_values||[],values=>graph().purpose_values=values);parent.append(purposes);parent.append(el('h3','Виды доступа'));editNamedArray(parent,item.access_types,'Вид доступа',{ownerID:item.id});parent.append(el('h3','Определения атрибутов'));editNamedArray(parent,item.attributes,'Атрибут',{kind:true,ownerID:item.id})}
function editNamedArray(parent,array,label,{kind=false,ownerID=''}={}){array.forEach((x,index)=>{const box=el('div','','subcard');identified(box,x);field(box,'Название',x.name,v=>x.name=v);if(kind)select(box,'Тип значения',x.kind,[{id:'string',name:'Текст'},{id:'integer',name:'Целое число'},{id:'boolean',name:'Да / нет'}],v=>{const used=names('resources').some(r=>Object.hasOwn(r.attributes||{},x.id))||[...names('layouts'),...names('policies')].some(p=>p.conditions?.some(c=>c.attribute===x.id));if(used||(x.values||[]).length){message('Тип уже используемого атрибута нельзя менять без изменения значений ресурсов и условий. Создайте новый атрибут.');render();return false;}x.kind=v;render()});if(kind&&x.kind==='string'){
  select(box,'Способ ввода',x.restrict_values?'list':'text',[{id:'text',name:'Свободный текст с подсказками'},{id:'list',name:'Выбор из списка'}],value=>{x.restrict_values=value==='list';render()});
  const dictionary=el('details','<summary>Варианты значений атрибута</summary>');dictionary.open=!!x.restrict_values;editDisplayDictionary(dictionary,x.values||[],values=>x.values=values,{technicalCodes:true});box.append(dictionary);
  if(x.restrict_values)box.append(el('p','Ресурсы и условия выбирают только варианты списка. Прежние значения сохраняются: перед сохранением сопоставьте несовпадающие значения.','hint'));
 }box.append(button('Удалить',()=>{const used=kind?(names('resources').some(r=>Object.hasOwn(r.attributes||{},x.id))||[...names('layouts'),...names('policies')].some(p=>p.conditions?.some(c=>c.attribute===x.id))):(names('resources').some(r=>r.category_id===ownerID)||[...names('layouts'),...names('policies')].some(p=>p.conditions?.some(c=>(c.kind==='access_eq'&&c.value===x.id)||(c.kind==='access_in'&&c.value?.includes(x.id)))));if(used){message(`Нельзя удалить ${label.toLowerCase()}: он используется ресурсом или условием политики. Сначала измените связанные записи.`);return}array.splice(index,1);markDirty();render()},'danger'));parent.append(box)});parent.append(button(`Добавить: ${label.toLowerCase()}`,()=>{array.push({id:id(kind?'attribute':'access'),name:`Новый ${label.toLowerCase()}`,...(kind?{kind:'string'}:{})});markDirty();render()}))}
function editResource(parent,item){if(state.authority?.config?.enabled){parent.append(el('p','Область: '+esc(state.authority.config.areas.find(a=>a.id===resourceArea(state.authority.config,graph(),item.id))?.name||'Система'),'source-label'));}parent.append(button('Посмотреть согласование',()=>{state.resourceConsentOpen=item.id;render();}));if(state.resourceConsentOpen===item.id)mountResourceConsent(parent,{resource:item,state,api,send,el,button,field,select,esc,render,renderRoute,renderDiagnostics,prepare:async()=>{if(state.dirty)await saveDraft();if(state.dirty||savePending)throw new Error('Сначала сохраните черновик.');await prepareDraft();if(!preparedMatchesDraft())throw new Error('Не удалось подготовить текущую ревизию.');return state.prepared;}});if(names('common_stages').length)parent.append(el('p','Смена категории, родителя или явных атрибутов может изменить охват защищённых требований. Эти изменения будут выделены при рассмотрении PR.','protected-notice'));select(parent,'Категория',item.category_id,categoryOptions(state.authority,graph(),item,state.session?.user?.id).map(c=>({...c,name:categoryLabel(state.authority,c)})),v=>{if((Object.keys(item.attributes||{}).length||item.disabled_access_type_ids?.length||item.layout_id||Object.keys(item.access_layout_ids||{}).length)&&!confirm('При смене категории явные атрибуты и отключённые виды доступа будут сброшены. Назначенная схема и исключения для видов доступа будут заменены предложением новой категории. Продолжить?')){render();return false;}item.category_id=v;if(graph().policy_semantics_version>=6){item.layout_id=suggestedLayout(graph(),v);delete item.access_layout_ids;}item.attributes={};item.disabled_access_type_ids=[];render()},{key:'category_id'});select(parent,'Структурный родитель',item.parent_id,possibleParents(graph(),item.id).filter(r=>!state.authority?.config?.enabled||state.authority.chief||can(state.authority.config,state.session.user.id,resourceArea(state.authority.config,graph(),r.id),'edit')),v=>{item.parent_id=v;if(state.authority?.config?.enabled&&!state.draft?.graph.resources.some(r=>r.id===item.id))item.owner_area_id=resourceArea(state.authority.config,graph(),v);render();},{empty:true,key:'parent_id'});check(parent,'Можно запрашивать доступ',item.requestable,v=>item.requestable=v);
  const category=names('categories').find(x=>x.id===item.category_id);if(!category)return;
  if(graph().policy_semantics_version>=6)editLayoutAssignment(parent,item,category);else parent.append(button('Перейти к явному назначению схем',previewLayoutMigration));
  multiple(parent,'Отключённые виды доступа',item.disabled_access_type_ids||[],category.access_types||[],v=>item.disabled_access_type_ids=v);
  parent.append(el('h3','Явные значения атрибутов'));parent.append(el('p','Снятая отметка означает отсутствие значения. Пустой текст, 0 и «нет» являются значениями.','hint'));item.attributes||=( {} );
  for(const attr of category.attributes||[]){const present=Object.hasOwn(item.attributes,attr.id);const box=el('div','','subcard');const toggle=check(box,`Задать: ${attr.name}`,present,yes=>{if(yes)item.attributes[attr.id]=attr.kind==='boolean'?false:attr.kind==='integer'?0:'';else delete item.attributes[attr.id];render()});if(present){if(attr.kind==='boolean')select(box,'Значение',String(item.attributes[attr.id]),[{id:'true',name:'Да (true)'},{id:'false',name:'Нет (false)'}],v=>item.attributes[attr.id]=v==='true');else if(attr.restrict_values)select(box,'Значение',item.attributes[attr.id],attr.values||[],v=>item.attributes[attr.id]=v,{key:'attribute:'+attr.id});else if(attr.kind==='string')suggestedField(box,'Значение',item.attributes[attr.id],v=>item.attributes[attr.id]=v,attr.values||[]);else field(box,'Значение',item.attributes[attr.id],v=>item.attributes[attr.id]=v,{type:'number',key:'attribute:'+attr.id})}parent.append(box)}
}
function ruleSection(parent,title,hint){const section=el('section','','rule-section');section.append(el('h3',esc(title)));if(hint)section.append(el('p',esc(hint),'hint'));parent.append(section);return section;}
function orderButtons(parent,items,index,label){
  for(const [offset,arrow,direction] of [[-1,'↑','Выше'],[1,'↓','Ниже']]){
    const control=button(arrow,()=>{[items[index],items[index+offset]]=[items[index+offset],items[index]];markDirty();render();});
    control.setAttribute('aria-label',`${direction}: ${label}`);focusKey(control,`${direction}:${items[index].id||items[index]}`);control.title=`${direction}: ${label}`;control.disabled=index+offset<0||index+offset>=items.length;parent.append(control);
  }
}
function editTemplate(parent,item){
  const section=ruleSection(parent,'Поиск замены по порядку','Сервис использует первый шаг с доступными кандидатами. Если замена не найдена, обязательная задача остаётся неразрешённой.');item.kinds||=[];
  item.kinds.forEach((kind,index)=>{const box=el('div','','subcard');select(box,`Шаг ${index+1}`,kind,replaceKinds.filter(choice=>choice.id===kind||!item.kinds.includes(choice.id)),v=>item.kinds[index]=v);const actions=el('div','','row');orderButtons(actions,item.kinds,index,`шаг ${index+1}`);actions.append(button('Удалить',()=>{item.kinds.splice(index,1);markDirty();render()},'danger'));box.append(actions);section.append(box)});
  const add=button('Добавить шаг',()=>{item.kinds.push(replaceKinds.find(choice=>!item.kinds.includes(choice.id)).id);markDirty();render()});add.disabled=item.kinds.length>=replaceKinds.length;section.append(add);
}

const conditionKinds=[
  {id:'category_eq',name:'Категория равна'}, {id:'resource_eq',name:'Ресурс равен'}, {id:'access_eq',name:'Вид доступа равен'},
  {id:'purpose_eq',name:'Код цели равен'}, {id:'duration_gt',name:'Срок больше дней'}, {id:'resource_attr_eq',name:'Атрибут ресурса равен'},
  {id:'access_in',name:'Вид доступа — одно из'},{id:'purpose_in',name:'Цель — одна из'},{id:'duration_gte',name:'Срок не меньше дней'},{id:'duration_lte',name:'Срок не больше дней'},
  {id:'resource_attr_in',name:'Атрибут — одно из'},{id:'resource_attr_gte',name:'Атрибут не меньше'},{id:'resource_attr_lte',name:'Атрибут не больше'},{id:'resource_attr_present',name:'Атрибут указан'},{id:'resource_attr_absent',name:'Атрибут не указан'}
];
function allAccessTypes(){const found=new Map();for(const c of names('categories'))for(const a of c.access_types||[])found.set(a.id,a);return [...found.values()]}
function allAttributes(owner={}){return attributeChoices(graph(),owner)}
const extendedKinds=new Set(['access_in','purpose_in','duration_gte','duration_lte','resource_attr_in','resource_attr_gte','resource_attr_lte','resource_attr_present','resource_attr_absent']);
function conditionAttributes(owner,kind){return allAttributes(owner).filter(a=>kind==='resource_attr_in'?a.kind==='string':['resource_attr_gte','resource_attr_lte'].includes(kind)?a.kind==='integer':true)}
function firstConditionValue(kind,owner={}){if(kind.endsWith('_in'))return [];if(kind.startsWith('duration_')||['resource_attr_gte','resource_attr_lte'].includes(kind))return 0;if(kind.endsWith('_present')||kind.endsWith('_absent'))return null;if(kind==='resource_attr_eq'){const attr=allAttributes(owner)[0];return attr?.kind==='boolean'?false:attr?.kind==='integer'?0:''}return ''}
function suggestedField(parent,label,value,update,suggestions=[]){const input=field(parent,label,value,update);if(suggestions.length){const list=el('datalist');list.id=id('suggestions');for(const item of suggestions){const option=el('option');option.value=item.id;option.label=item.name;list.append(option);}input.setAttribute('list',list.id);parent.append(list);}return input;}
function editValueList(parent,condition,choices=[],strict=false){
 condition.value||=[];
 condition.value.forEach((value,index)=>{const row=el('div','','row');if(strict)select(row,`Значение ${index+1}`,value,choices.filter(x=>x.id===value||!condition.value.includes(x.id)),v=>{condition.value[index]=v;render()});else suggestedField(row,`Значение ${index+1}`,value,v=>condition.value[index]=v,choices);row.append(button('Убрать значение',()=>{condition.value.splice(index,1);markDirty();render()},'danger'));parent.append(row)});
 const add=button('Добавить значение',()=>{condition.value.push(strict?choices.find(x=>!condition.value.includes(x.id))?.id||'':'');markDirty();render()});add.disabled=condition.value.length>=32||(strict&&choices.every(x=>condition.value.includes(x.id)));parent.append(add);
}
function editConditions(parent,owner){owner.conditions||=[];parent=ruleSection(parent,'1. Когда применяется','Все условия соединены «И». Ресурс в условии означает только этот узел. Значения атрибутов берутся с самого ресурса.');
 parent.append(el('p',esc(owner.conditions.length?owner.conditions.map(c=>conditionText(c,graph())).join(' И '):'Общее правило: все допустимые заявки'),'policy-description'));
 if(graph().policy_semantics_version===2)parent.append(el('p','Черновик использует сравнения версии 2. Прежние опубликованные снимки сохраняют свои правила.','hint'));
 if(!owner.conditions.length)parent.append(el('p','Без условий: подходит ко всем заявкам. Проверьте, что это намеренное общее правило.','order-warning'));
 owner.conditions.forEach((condition,index)=>{const box=el('div','','subcard condition-row');select(box,`Условие ${index+1}`,condition.kind,conditionKinds,v=>{condition.kind=v;delete condition.attribute;condition.value=firstConditionValue(v,owner);if(v.startsWith('resource_attr_'))condition.attribute=conditionAttributes(owner,v)[0]?.attributeID||'';if(extendedKinds.has(v))graph().policy_semantics_version=Math.max(2,graph().policy_semantics_version||1);render()},{key:'condition:'+index});
  if(condition.kind==='category_eq')select(box,'Категория',condition.value,names('categories'),v=>{condition.value=v;render()});
  if(condition.kind==='resource_eq')select(box,'Ресурс',condition.value,resourceChoices(graph(),owner),v=>{condition.value=v;render()});
  if(condition.kind==='access_eq')select(box,'Вид доступа',condition.value,accessChoices(graph(),owner),v=>{condition.value=v;render()});
  if(condition.kind==='purpose_eq')suggestedField(box,'Код цели',condition.value,v=>condition.value=v,graph().purpose_values||[]);
  if(condition.kind==='access_in')editValueList(box,condition,accessChoices(graph(),owner),true);
  if(condition.kind==='purpose_in')editValueList(box,condition,graph().purpose_values||[]);
  if(condition.kind.startsWith('duration_'))field(box,condition.kind==='duration_gt'?'Больше чем дней':condition.kind==='duration_gte'?'Не меньше дней':'Не больше дней',condition.value,v=>condition.value=v,{type:'number'});
  if(condition.kind.startsWith('resource_attr_')){
   const attrs=conditionAttributes(owner,condition.kind),chosen=conditionAttributeChoice(graph(),owner,condition);
   select(box,'Атрибут',chosen?.id||'',attrs,v=>{const attr=attrs.find(x=>x.id===v);condition.attribute=attr?.attributeID||'';condition.value=condition.kind.endsWith('_in')?[]:condition.kind.endsWith('_present')||condition.kind.endsWith('_absent')?null:attr?.kind==='boolean'?false:attr?.kind==='integer'?0:'';render()});
   if(!chosen)box.append(el('p','Выберите определение атрибута совместимой категории и типа.','order-warning'));
   if(new Set(attrs.filter(a=>a.attributeID===condition.attribute).map(a=>a.kind)).size>1)box.append(el('p','В общем правиле этот ID имеет разные типы в категориях. Сравнение проверяет выбранный тип; наличие значения проверяется независимо от типа.','order-warning'));
   if(condition.kind==='resource_attr_in')editValueList(box,condition,chosen?.values||[],!!chosen?.restrict_values);
   else if(condition.kind.endsWith('_present')||condition.kind.endsWith('_absent'))box.append(el('p',condition.kind.endsWith('_present')?'Подходит, если на самом ресурсе указано значение. Пустой текст, 0 и «нет» тоже являются значениями.':'Подходит, если значение на самом ресурсе отсутствует. Значения родителей не учитываются.','hint'));
   else if(chosen?.kind==='boolean')select(box,'Значение',String(condition.value),[{id:'true',name:'Да (true)'},{id:'false',name:'Нет (false)'}],v=>condition.value=v==='true');
   else if(chosen?.kind==='integer')field(box,'Значение',condition.value,v=>condition.value=v,{type:'number'});
   else if(chosen?.restrict_values)select(box,'Значение',condition.value,chosen.values||[],v=>condition.value=v);
   else suggestedField(box,'Значение',condition.value,v=>condition.value=v,chosen?.values||[]);
  }
  box.dataset.conditionIndex=index;const warning=el('p','','field-error');warning.id=`condition-error-${index}`;warning.dataset.conditionError='';warning.setAttribute('role','status');box.append(warning);
  box.append(button('Удалить условие',()=>{owner.conditions.splice(index,1);markDirty();render()},'danger'));parent.append(box)});
 parent.append(button('Добавить условие',()=>{owner.conditions.push({kind:'category_eq',value:firstConditionValue('category_eq')});markDirty();render()}));
}
function canEditCommon(){return !state.session?.enabled||state.session.user?.role==='admin'&&(!state.authority?.config?.enabled||state.authority.chief);}
function editCommonStage(parent,item){
  const references=names('policies').filter(p=>p.tasks?.some(t=>t.position===item.id));
  parent.append(el('p','Этап задаёт место в последовательности. Область и условия каждой политики определяют, какие задачи появятся.','hint'));
  const candidates=names('resources').filter(r=>r.requestable),context=state.ruleContext.resource||state.selected.resources;let selected=state.commonStageResource??(candidates.some(r=>r.id===context)?context:'');const preview=el('section','','common-stage-preview');parent.append(preview);select(preview,'Фильтр по ресурсу',selected,candidates,v=>{state.commonStageResource=v;render();},{empty:true,draft:false});
  select(parent,'Часть общего маршрута',item.phase,commonPhases,value=>{item.phase=value;render();});
  select(parent,'Тип общего этапа',item.kind,positionKinds,value=>{if(references.length){message('Сначала переместите использующие этап задачи.');return false;}item.kind=value;render();});
  parent.append(el('p','Общее начало → локальные согласования → общее завершение. Этап появляется при наличии применимой задачи. Здесь могут быть защищённые и локальные задачи. Порядок внутри каждой общей части задаётся явно.','hint'));
  const phases=names('common_stages').filter(s=>s.phase===item.phase),index=phases.indexOf(item),actions=el('div','','row');
  for(const [offset,label] of [[-1,'Выше'],[1,'Ниже']]){const control=button(label,()=>{const next=phases[index+offset],all=graph().common_stages,a=all.indexOf(item),b=all.indexOf(next);[all[a],all[b]]=[all[b],all[a]];markDirty();render();});control.disabled=index+offset<0||index+offset>=phases.length;actions.append(control);}parent.append(actions);
  const cards=el('div');preview.append(cards);
  const show=allowed=>{cards.replaceChildren();for(const policy of references){if(allowed&&!allowed.has(policy.id))continue;const card=el('article','','subcard');if(policy.protected)card.classList.add('protected-common');card.append(button(policy.name,()=>openEntity('policies',policy.id)),el('p','Область: '+esc(policyScopeText(graph(),policy))),el('p','Условия: '+esc(policy.conditions?.map(c=>conditionText(c,graph())).join(' И ')||'Все допустимые заявки')));for(const task of policy.tasks.filter(t=>t.position===item.id))card.append(el('p',esc(configuredTaskLabel(policy,task,graph()))));cards.append(card);}if(!cards.childElementCount)cards.append(el('p','Подходящих политик в этом этапе не найдено.'));};
  if(!selected)show(null);else{cards.append(el('p','Исследуем применимость к ресурсу…'));researchSend('/admin/policy-context','POST',{graph:graph(),resource_id:selected}).then(result=>{if(!cards.isConnected)return;if(result.complete===false){cards.replaceChildren(el('p','Исследование неполное. Применимость остальных политик не установлена.','order-warning'));return;}show(new Set((result.pairs||[]).flatMap(pair=>pair.policy_ids||[])));}).catch(e=>{if(cards.isConnected)cards.replaceChildren(el('p',esc(e.message),'order-warning'));});}
}
function editLayout(parent,item){
  if(graph().policy_semantics_version<6){parent.append(button('Перейти к явному назначению схем',previewLayoutMigration));editConditions(parent,item);}else{parent.append(el('p','Схема задаёт порядок этапов. Она назначается в карточке ресурса; условия добавления задач задаются политиками.','hint'));const bindings=names('resources').filter(r=>r.layout_id===item.id||Object.values(r.access_layout_ids||{}).includes(item.id));for(const resource of bindings)parent.append(button('Использует: '+resource.name,()=>openEntity('resources',resource.id)));if(!bindings.length)parent.append(el('p','Пока не назначена ресурсам. После настройки выберите её в карточке ресурса.','hint'));}
  item.positions||=[];
  renderContextualEditor(parent,item,'layouts');
  if(graph().policy_semantics_version>=6)return;
  const replacements=ruleSection(parent,'Явная замена схемы','Замена влияет на выбор последовательности. Все подходящие политики продолжают добавлять задачи.');
  multiple(replacements,'Какие схемы заменяет эта схема',item.replaces_layout_ids||[],names('layouts').filter(x=>x.id!==item.id),v=>item.replaces_layout_ids=v);
}
function editContextPosition(box,position,layout){
  field(box,'Название этапа',position.name||'',value=>position.name=value,{key:'position-name:'+position.id});
  const references=names('policies').flatMap(policy=>(policy.tasks||[]).filter(task=>task.position===position.id).map(task=>({policy,task})));
  select(box,'Тип',position.kind,positionKinds,value=>{if(references.length){message('Сначала переместите задачи, использующие эту позицию.');return false;}position.kind=value;render()});
  const actions=el('div','','row'),index=layout.positions.indexOf(position);orderButtons(actions,layout.positions,index,`локальный этап ${index+1}`);
  actions.append(button('Удалить этап',()=>{if(references.length){message('Позицию используют политики: '+[...new Set(references.map(r=>r.policy.name))].join(', '));return;}layout.positions.splice(index,1);markDirty();render();},'danger'));box.append(actions);
}
function currentRouteView(owner,kind){
  state.routeViews||={};const key=kind+':'+owner.id;
  if(!state.routeViews[key]){
    const resources=kind==='layouts'&&graph().policy_semantics_version>=6?graph().resources.filter(r=>r.requestable&&(r.layout_id===owner.id||Object.values(r.access_layout_ids||{}).includes(owner.id))):[];
    state.routeViews[key]={mode:'possible',resource:resources.length===1?resources[0].id:'',access:'',layoutID:''};
  }
  return state.routeViews[key];
}
function contextualInput(owner,kind,view){
  const input=routeContextInput(graph(),owner,kind,view);
  input.resource_id=owner.conditions?.find(c=>c.kind==='resource_eq')?.value||view.resource||'';
  return input;
}
function syncEditorResearch(){
  if(!['layouts','policies'].includes(state.page))return;
  const owner=names(state.page).find(item=>item.id===state.selected[state.page]);if(!owner)return;
  if(state.page==='policies'){choiceResearch.sync({graph:graph(),policy_id:owner.id});if(state.exceptionsOpen?.[owner.id]||owner.exclude_task_ids?.length)interactionResearch.sync({graph:graph(),policy_id:owner.id});}
  const view=currentRouteView(owner,state.page);if(view.mode!=='exact')routeResearch.sync(contextualInput(owner,state.page,view));
}
function renderContextualEditor(parent,owner,kind){
  const view=currentRouteView(owner,kind),holder=el('div');parent.append(holder);
  const display=()=>{
    if(!holder.isConnected)return;
    const focus=captureFocus(),previousCounts=focusCounts;focusCounts={};holder.replaceChildren();
    mountContextualRoute(holder,{graph:graph(),owner,kind,view,snapshot:routeResearch.snapshot,el,button,field,select,esc,
      onViewChange:next=>{Object.assign(view,next);render();},refresh:()=>routeResearch.refresh(),
      openPolicy:policyID=>{state.returnTo={collection:kind,id:owner.id};openEntity('policies',policyID);},
      editPosition:editContextPosition,addTask:position=>createRuleDialog(position,{resource:owner.conditions?.find(c=>c.kind==='resource_eq')?.value||view.resource||'',category:owner.conditions?.find(c=>c.kind==='category_eq')?.value||''}),addPosition:()=>{owner.positions.push({id:id('position'),kind:'parallel'});markDirty();render();},
      renderCalculation:root=>renderEditorCalculation(root,owner,kind,view)});
    for(const control of holder.querySelectorAll('[data-focus-key]'))control.dataset.focusKey='contextual:'+control.dataset.focusKey;
    focusCounts=previousCounts;restoreFocus(focus);
  };
  state.routeContextDisplay=display;
  if(view.mode==='exact')routeResearch.clear();else routeResearch.sync(contextualInput(owner,kind,view));
  // The whole editor is attached after this function returns.
  queueMicrotask(display);
}
function preparedMatchesDraft(){return !!state.prepared&&!state.dirty&&!state.editorSourceStale&&state.prepared.source?.draft_id===state.draft?.id&&state.prepared.source?.draft_revision===state.draft?.revision;}
function renderEditorCalculation(root,owner,kind,view){
  const current=preparedMatchesDraft();
  root.append(el('p',current?`Подготовлена ревизия ${state.prepared.source.draft_revision} черновика ${esc(state.prepared.source.draft_id)} · версия ${esc(state.prepared.version_id)}.`:'Для расчёта текущих правок сохраните и подготовьте весь черновик. Поля заявки сохранятся.','hint'));
  const prepare=button('Сохранить весь черновик и подготовить для расчёта',async()=>{
    if(state.dirty)await saveDraft();if(state.dirty||savePending)return;
    await prepareDraft();render();
  },'action');prepare.disabled=!!savePending||state.loading;root.append(prepare);
  if(!state.testRequest){
    state.testRequest=initialTestRequest(graph());const resource=owner.conditions?.find(c=>c.kind==='resource_eq')?.value||view.resource;
    if(resource){state.testRequest.resource_id=resource;state.testRequest.access_type_id=view.access||owner.conditions?.find(c=>c.kind==='access_eq')?.value||availableAccessTypes(graph(),resource)[0]?.id||'';}
  }
  renderTestForm(root,{editor:true});
}
function allPositions(source){return positionChoices(state.graph,source);}

function freshContextResearch(){const route=routeResearch.snapshot.result;if(route?.selection.policy_id===state.selected.policies)return route;return contextResearch?.fingerprint===conditionFingerprint(graph())?contextResearch.result:null;}
function taskPositionChoices(policy,task){
  if(policy.protected)return commonPositionChoices(graph(),task.source);
  return placementChoices(graph(),choiceResearch.snapshot.result,task.source,policy.id);
}
function renderPolicySchemes(parent,policy){renderContextualEditor(parent,policy,'policies');}
function createPolicyScheme(policy,task=null){
  const assigned=graph().policy_semantics_version>=6;
  const resource=graph().resources.find(r=>r.id===policy.conditions?.find(c=>c.kind==='resource_eq')?.value);
  const access=policy.conditions?.find(c=>c.kind==='access_eq')?.value;
  const current=assigned&&resource?graph().layouts.find(l=>l.id===assignedLayout(graph(),resource.id,access)):null;
  const positions=clone(current?.positions||[]);
  const position={id:id('position'),kind:task?.source==='reverse_uses'?'reverse_uses_sequence':'parallel',name:task?name('roles',task.role_id):'Согласование'};
  positions.push(position);
  const layout={...makeEntity('layouts'),name:'Схема · '+policy.name,conditions:assigned?[]:clone(policy.conditions||[]),positions};
  graph().layouts.push(layout);if(task)task.position=position.id;markDirty();state.returnTo={collection:'policies',id:policy.id};openEntity('layouts',layout.id);
  message(assigned?'Создан отдельный порядок с сохранением этапов прежней схемы. Назначьте его в карточке ресурса: интерфейс покажет последствия. До назначения он не используется.':'Создана схема черновика. Проверьте условия выбора и пересечения; публикация не выполнена.');
}
function createSharedStage(policy,task){
  const dialog=el('dialog','','confirmation');dialog.setAttribute('aria-label','Создать общий этап');dialog.append(el('h2','Создать этап общей схемы'));
  const position={id:id('position'),kind:task.source==='reverse_uses'?'reverse_uses_sequence':'parallel',name:''},selected=[];
  field(dialog,'Название нового этапа','',value=>position.name=value,{draft:false,required:true});
  let after='';const endChoice=id('end');select(dialog,'После какого этапа',endChoice,[{id:endChoice,name:'Добавить в конец выбранных схем'},...placementChoices(graph(),choiceResearch.snapshot.result,task.source,policy.id).filter(p=>!names('common_stages').some(s=>s.id===p.id))],value=>after=value===endChoice?'':value,{draft:false});
  dialog.append(el('p','Выберите схемы явно. Новый этап будет добавлен во все отмеченные варианты, а задача размещена на нём. Остальные задачи сохранят места.','hint'));
  const layouts=potentialLayouts(graph(),choiceResearch.snapshot.result,policy.id);
  for(const layout of layouts){const label=el('label',esc(layout.name),'check');const input=document.createElement('input');input.type='checkbox';input.onchange=()=>{const at=selected.indexOf(layout.id);if(input.checked&&at<0)selected.push(layout.id);else if(!input.checked&&at>=0)selected.splice(at,1);};label.prepend(input);dialog.append(label);}
  const feedback=el('p','','field-error');feedback.setAttribute('role','alert');dialog.append(feedback);
  dialog.append(button('Отмена',()=>dialog.close()),button('Создать и разместить задачу',()=>{try{
    if(!position.name.trim())throw new Error('Введите название нового этапа.');insertSharedPosition(graph(),selected,position,after);task.position=position.id;dialog.close();markDirty();render();message('Общий этап создан в выбранных схемах черновика. Проверьте новый порядок до публикации.');
  }catch(error){feedback.textContent=error.message;}},'action'));dialog.addEventListener('close',()=>dialog.remove(),{once:true});document.body.append(dialog);dialog.showModal();
}
function renderPolicyExceptions(parent,policy){
  const section=el('details','','rule-section policy-exceptions');section.append(el('summary','Явные исключения · '+(policy.exclude_task_ids?.length||0)));section.open=!!state.exceptionsOpen?.[policy.id]||!!policy.exclude_task_ids?.length;parent.append(section);
  const holder=el('div');section.append(holder);
  const start=()=>interactionResearch.sync({graph:graph(),policy_id:policy.id});
  section.addEventListener('toggle',()=>{if(!section.isConnected)return;(state.exceptionsOpen||={})[policy.id]=section.open;if(section.open)start();});
  const display=()=>{
    if(!holder.isConnected)return;const focus=captureFocus();holder.replaceChildren();
    holder.append(el('p','Исключение убирает выбранную задачу только при совместном совпадении условий. Оно не требуется для добавления обычного согласования.','hint'));
    const snapshot=interactionResearch.snapshot,result=snapshot.result?.policy_id===policy.id?snapshot.result:null;
    holder.append(el('p',snapshot.pending?'Проверяем совместные условия…':snapshot.error?esc(snapshot.error):result?'Совместные требования исследованы.':'Выберите область политики; применимость ещё не установлена.','hint'),button('Обновить исключения',()=>interactionResearch.refresh()));
    field(holder,'Причина исключения защищённых задач',policy.exception_reason||'',value=>{if(value){policy.exception_reason=value;graph().policy_semantics_version=Math.max(4,graph().policy_semantics_version||1);}else delete policy.exception_reason;},{key:'exception_reason'});
    const choices=exceptionChoices(graph(),result,policy.exclude_task_ids||[]),chosen=new Set(policy.exclude_task_ids||[]);
    const append=(root,item)=>{const row=el('div','','exception-choice');if(item.policy.protected)row.classList.add('protected-common');check(row,item.name,chosen.has(item.task.id),yes=>{yes?chosen.add(item.task.id):chosen.delete(item.task.id);policy.exclude_task_ids=[...chosen];if(item.policy.protected)graph().policy_semantics_version=Math.max(4,graph().policy_semantics_version||1);});if(item.status!=='interacts')row.append(el('p','Прежняя ссылка сохранена. Совместимость сейчас '+(item.status==='no_intersection'?'исключена.':'не установлена.'),'order-warning'));root.append(row);};
    for(const item of choices.available)append(holder,item);
    if(result&&!choices.available.length)holder.append(el('p','Совместных задач для исключения не найдено.','hint'));
    if(choices.saved.length){const saved=el('details','<summary>Ранее выбранные задачи требуют внимания</summary>');for(const item of choices.saved)append(saved,item);holder.append(saved);}
    if(result&&choices.unknown.length){const unknown=el('details',`<summary>Применимость не установлена: ${choices.unknown.length}</summary>`);unknown.append(el('p','Неизвестные задачи не скрываются как неприменимые и не предлагаются как подтверждённые. Уточните область или повторите исследование.'));for(const item of choices.unknown)unknown.append(el('p',esc(item.name)));holder.append(unknown);}
    restoreFocus(focus);
  };
  state.exceptionDisplay=display;if(section.open)start();queueMicrotask(display);
}
function fixRoleAssignment(policy,task,collection,entityID,roleID){state.roleReturn={policyID:policy.id,taskID:task?.id,roleID};openEntity(collection,entityID);message('Исправьте назначения в текущем черновике, затем вернитесь к выбору согласующих. Все локальные правки сохранены в форме.');}
function editPolicy(parent,item){
  choiceResearch.sync({graph:graph(),policy_id:item.id});
  if(item.protected&&!canEditCommon()){
    parent.append(el('p','Защищённая политика · только просмотр','protected-badge'),el('p',esc(item.conditions?.map(c=>conditionText(c,graph())).join(' И ')||'Все допустимые заявки')),el('p',esc(scopeSummary(graph(),item.resource_scope))));
    for(const task of item.tasks||[])parent.append(el('p',esc(configuredTaskLabel(item,task,graph()))),el('p','Общий этап: '+esc(name('common_stages',task.position)),'hint'));
    renderPolicySchemes(parent,item);
    return;
  }
  const protection=ruleSection(parent,'Уровень требования','Защита запрещает произвольно убирать требование. Область задаётся отдельно; этап определяет место в последовательности.');
  const toggle=check(protection,'Защищённая политика',!!item.protected,value=>{item.protected=value;if(value)graph().policy_semantics_version=Math.max(4,graph().policy_semantics_version||1);render();});toggle.disabled=!canEditCommon();
  if(!canEditCommon())protection.append(el('p','Уровень защиты устанавливает администратор.','hint'));
  if(item.protected)protection.classList.add('protected-common');
  const commonHelp=el('a','Как настроить общие требования и локальные схемы');commonHelp.href='/common-requirements-guide.html';commonHelp.target='_blank';protection.append(commonHelp);
  const epoch=draftEpoch,recipeContext=ownerContext(item,graph());mountRuleRecipes(parent,{graph:graph(),policy:item,context:recipeContext.resource||recipeContext.category?recipeContext:state.ruleContext,newID:id,roleResearch,researchSend,open:state.recipeOpen?.[item.id],onToggle:open=>{(state.recipeOpen||={})[item.id]=open;},onCreate:policy=>{if(epoch!==draftEpoch)return;addEntity('policies',policy);message('Создано новое правило по рецепту. Проверьте область, задачу и схему, затем сохраните весь граф.');}});
  mountResourceScope(parent,item,{graph,el,button,select,check,render,markDirty,state});if(item.resource_scope&&item.conditions?.some(c=>c.kind==='resource_eq'))parent.append(el('p','Условие «Ресурс равен» ограничивает политику одним ресурсом даже при выборе потомков. Удалите его, если правило должно охватывать всю выбранную область.','hint'));editConditions(parent,item);item.tasks||=[];
  const tasks=ruleSection(parent,'Обязательные задачи','Все подходящие политики добавляют задачи. Название и порядок политик не задают порядок согласования: его определяет выбранная схема.');
  item.tasks.forEach((task,index)=>{
    const box=el('article','','subcard policy-task');box.dataset.taskId=task.id;box.append(el('h4',`Задача ${index+1}`));
    const who=ruleSection(box,'2. Кто согласует');
    select(who,'Откуда выбирать ресурс',task.source,[{id:'target',name:'Целевой ресурс'},{id:'reverse_uses',name:'Использующие системы'}],value=>{task.source=value;render()});
    rolePickers.push(mountRolePicker(who,{getGraph:graph,getPolicy:()=>item,getSource:()=>task.source,getValue:()=>task.role_id,onChange:value=>{task.role_id=value;markDirty();},research:roleResearch,onFix:(collection,entityID,roleID)=>fixRoleAssignment(item,task,collection,entityID,roleID)}));
    select(who,'Сколько согласий',task.mode,[{id:'any_one',name:'Достаточно одного'},{id:'all',name:'Нужны все'}],value=>{task.mode=value;render()});
    who.append(el('p',task.mode==='all'?'Каждый найденный владелец обязателен. Место отсутствующего закрывает один доступный заместитель; остальные владельцы остаются обязательными.':'Достаточно одного доступного кандидата. Пока доступен хотя бы один исходный владелец, его коллегам замены не добавляются.','hint'));
    const where=ruleSection(box,'3. На каком этапе',item.protected?'Это общий этап до или после локальной части. Он сохраняется при выборе любой локальной схемы.':'Выберите локальное место или явно добавьте обычную задачу в общий параллельный этап. Область и защита политики сохраняются.');
    const available=taskPositionChoices(item,task);select(where,'Этап согласования',task.position,available,value=>{task.position=value;if(!item.protected&&names('common_stages').some(p=>p.id===value))graph().policy_semantics_version=Math.max(5,graph().policy_semantics_version||1);render()},{key:'task-position:'+index});
    if(item.protected){where.classList.add('protected-common');where.append(el('p','Общий этап включается независимо от локальной схемы.','hint'),button('Настроить общие этапы',()=>{state.returnTo={collection:'policies',id:item.id};nav('common_stages');}));}
    else where.append(button('Создать этап после…',()=>createSharedStage(item,task)));
    if(!item.protected)where.append(button('Создать схему для этого правила',()=>createPolicyScheme(item,task)));
    if(task.position&&!available.some(p=>p.id===task.position))where.append(el('p','Ранее выбранное место сохранено, но его применимость в этой области не установлена. Проверьте схемы.','order-warning'));
    const placements=names('layouts').flatMap(layout=>(layout.positions||[]).flatMap((position,index)=>position.id===task.position?[`${layout.name}: этап ${index+1}`]:[]));
    if(placements.length)where.append(el('p',`Размещена в схемах: ${esc(placements.join('; '))}`,'hint'));
    const replacement=ruleSection(box,'4. Как заменить','Без шаблона недоступный обязательный согласующий блокирует готовность маршрута.');
    select(replacement,'Шаблон замены',task.replacement_template_id,names('replacement_templates'),value=>task.replacement_template_id=value,{empty:true});
    box.append(button('Удалить задачу',()=>{const users=names('policies').filter(policy=>policy.exclude_task_ids?.includes(task.id));if(users.length){message(`Нельзя удалить: задачу исключают политики ${users.map(policy=>policy.name).join(', ')}.`);return;}item.tasks.splice(index,1);markDirty();render()},'danger'));identified(box,task);tasks.append(box);
  });
  state.choiceDisplay=()=>{if(!tasks.isConnected)return;const focus=captureFocus();for(const box of tasks.querySelectorAll('[data-task-id]')){const task=item.tasks.find(t=>t.id===box.dataset.taskId),control=box.querySelector('select[data-field^=task-position]');if(!task||!control)return;const value=task.position,choices=taskPositionChoices(item,task);control.replaceChildren(new Option('— выберите —',''));for(const option of choices)control.add(new Option(option.name,option.id));if(value&&!choices.some(x=>x.id===value))control.add(new Option('Ранее выбранное место · '+value,value));control.value=value||'';}restoreFocus(focus);};
  tasks.append(button('Добавить задачу',()=>{item.tasks.push({id:id('task'),position:'',source:'target',role_id:'',mode:'any_one'});markDirty();render()}));
  renderPolicyExceptions(parent,item);
  renderPolicySchemes(parent,item);const scope=el('details','<summary>Статический охват правила · без срока и цели</summary>','policy-shared-context');renderPolicyScope(scope,item);parent.append(scope);
}

function renderPolicyScope(parent,item){
  const box=ruleSection(parent,'Потенциальный охват','Совпадение статических условий не гарантирует готовый маршрут. Общие и частные политики складываются; итог зависит от схем, исключений, назначений и доступности.');box.classList.add('policy-scope');
  box.append(el('p',esc(scopeSummary(graph(),item.resource_scope)),'policy-description'));
  box.append(el('p',esc(item.conditions?.length?item.conditions.map(c=>conditionText(c,graph())).join(' И '):'Общее правило: все допустимые заявки'),'policy-description'));
  const feedback=el('div');feedback.setAttribute('role','status');box.append(feedback);
  box.append(button('Показать потенциальный охват',async()=>{
    const sent=JSON.stringify(graph());feedback.textContent='Проверка области…';
    try{const context=ownerContext(item,graph());const result=await send('/admin/policy-context','POST',{graph:JSON.parse(sent),resource_id:context.resource,category_id:context.category});
      if(JSON.stringify(graph())!==sent){feedback.textContent='Область устарела: поля изменились. Повторите проверку.';return;}
      feedback.innerHTML='';feedback.dataset.source=sent;
      if(result.invalid_conditions[item.id]){feedback.append(el('p','Заполните или исправьте условия. Применимость пока не установлена.','order-warning'));return;}
      const pairs=result.pairs.filter(pair=>pair.policy_ids.includes(item.id));
      feedback.append(el('p',`Потенциально: ${pairs.length} пар ресурс/доступ · проверено ${result.inspected_pairs}${result.complete?'':' · исследование неполное'}`));
      const dependencies=item.conditions.filter(c=>c.kind.startsWith('duration_')||c.kind.startsWith('purpose_'));
      feedback.append(el('p',`Зависит от заявки: ${esc(dependencies.map(c=>conditionText(c,graph())).join('; ')||'нет условий срока/цели')}`));
      if(!pairs.length)feedback.append(el('p','Нулевой охват текущего каталога — предупреждение; публикацию определяют обязательные проверки.','order-warning'));
      if(item.resource_scope){
        const covered=new Set(pairs.map(pair=>pair.resource_id)),facts=scopeFacts(graph(),item.resource_scope),list=el('details','<summary>Ресурсы области и результат исследования</summary>');
        for(const resource of graph().resources||[]){const reason=scopeReason(graph(),item.resource_scope,resource.id,facts);if(reason==='outside_root')continue;const text=reason?scopeReasonLabels[reason]:!resource.requestable?'Доступ к узлу не запрашивается':covered.has(resource.id)?'Потенциально подходит; маршрут нужно проверить':result.complete?'Нет совпадения статических условий для доступных видов доступа':'Не установлено: исследование неполное';list.append(el('p',`${esc(resourcePath(graph(),resource.id))} · ${esc(text)}`));}feedback.append(list);
      }

      for(const pair of pairs.slice(0,256))feedback.append(el('p',`${esc(name('resources',pair.resource_id))} · ${esc(allAccessTypes().find(a=>a.id===pair.access_id)?.name||pair.access_id)}`,'scope-pair'));
      for(const warning of result.assignment_warnings?.[item.id]||[])feedback.append(el('p',esc(({'no_assignment':'Для обязательной роли нет назначения','empty_group':'Пустая назначенная группа','no_using_resources':'Нет использующих систем'}[warning.code]||warning.code)+' · '+name('resources',warning.resource_id)+(warning.group_id?' · '+name('groups',warning.group_id):'')),'order-warning'));if(result.warnings_truncated)feedback.append(el('p','Часть предупреждений об отношениях не показана: проверьте подготовленный маршрут.','hint'));
      if(pairs.length>256)feedback.append(el('p',`Показаны первые 256 пар из ${pairs.length}.`,'hint'));
    }catch(error){feedback.textContent=`Область не проверена: ${error.message}`;}
  }));
}
function graphName(g,collection,key){const item=g?.[collection]?.find(x=>x.id===key);return item?optionLabel(g,collection,item):key||'—'}
function renderGraph(root) {
  root.innerHTML=heading('Граф отношений','Выберите узел и нажмите «Сфокусироваться на узле», чтобы скрыть лишнее и открыть компактное окружение. Отношения редактируются явными действиями черновика.');
  const g=state.viewGraph||state.graph;
  if(!g){root.append(el('div','Откройте черновик или опубликованную конфигурацию.','empty'));return;}
  const readOnly=!!state.viewGraph;
  const context=readOnly?'version:'+state.viewVersionID:'draft:'+state.draft.id;
  const source=el('div',`Источник: <strong>${readOnly?'опубликованная версия · только просмотр данных':'текущий черновик'}</strong> · ${esc(readOnly?state.viewVersionID:state.draft.id)}${!readOnly?' · ревизия '+state.draft.revision:''}${state.dirty&&!readOnly?' · не сохранено':''}`,'card row graph-source');
  if(readOnly&&state.draft) source.append(button('Показать черновик',()=>{state.viewGraph=null;state.viewVersionID=null;render();}));
  if(!readOnly) source.append(button('Сохранить весь граф',saveDraft,'action'));
  root.append(source);
  graphWorkspace=mountGraphWorkspace(root,{graph:g,context,readOnly,
    onEdit:(collection,entityID)=>{state.selected[collection]=entityID;nav(collection);},
    initialSelection:state.selected.graph||'',revealSelection:!!state.graphReveal,focusSelection:!!state.graphFocus,
    onSelection:(kind,key)=>{state.selected.graph=key;syncRoute(true);},
    onCommit:(type,values,edge)=>{if(!readOnly)applyRelation(type,values,edge);},
    onDelete:edge=>{if(!readOnly)return removeRelation(edge);}

  });
  state.graphReveal=false;state.graphFocus=false;
  if(state.conflict)renderConflict();
}

function evidenceText(g,step){const x=(g?.[step.Kind==='assignment'?'assignments':step.Kind==='membership'?'memberships':'replacements']||[]).find(a=>a.id===step.ID);if(!x)return `${step.Kind} ${step.ID}`;
  if(step.Kind==='assignment')return `назначение ${x.subject_kind==='person'?graphName(g,'people',x.subject_id):graphName(g,'groups',x.subject_id)} на роль «${graphName(g,'roles',x.role_id)}» у «${graphName(g,'resources',x.resource_id)}»`;
  if(step.Kind==='membership')return `членство ${graphName(g,'people',x.person_id)} в группе «${graphName(g,'groups',x.group_id)}»`;
  return `замена ${graphName(g,'people',x.person_id)} → ${graphName(g,'people',x.replacement_person_id)} (${replaceKinds.find(kind=>kind.id===x.kind)?.name||x.kind})`;
}
function openDiagnosticTarget(collection,entityID,versionID,section=''){
  const record=state.graph?.[collection]?.find(x=>x.id===entityID);
  if(!state.draft||!record){message('Запись отсутствует в текущем черновике. Откройте исходный черновик и проверьте устойчивый ID.');return;}
  const origin=`Исправляется текущий черновик ${state.draft.id}, ревизия ${state.draft.revision}. Расчёт относится к снимку ${versionID||'из результата'}; сохранённый снимок не редактируется.`;
  if(['layouts','policies'].includes(state.page)&&(collection!==state.page||entityID!==state.selected[state.page]))state.returnTo={collection:state.page,id:state.selected[state.page]};
  openEntity(collection,entityID,origin);
  const target=section==='uses'?document.querySelector('[data-using-order]'):section==='task'?document.querySelector('.policy-task'):document.querySelector('[data-entity-form]');
  target?.scrollIntoView({block:'start'});const control=target?.querySelector('input,select,button');control?.focus({preventScroll:true});
}
function renderReasonActions(parent,reason,g,versionID){
  if(!state.draft)return;
  const resource=state.graph?.resources?.find(x=>x.id===reason.ResourceID),policy=state.graph?.policies?.find(x=>x.id===reason.PolicyID);
  if(resource){
    const label=reason.Code==='USING_RESOURCE_ORDER_UNDEFINED'?'Исправить порядок использующих систем в черновике':'Проверить назначения и связи ресурса в черновике';
    parent.append(button(label,()=>openDiagnosticTarget('resources',resource.id,versionID,reason.Code==='USING_RESOURCE_ORDER_UNDEFINED'?'uses':'')));
    parent.append(button('Показать ресурс на графе черновика',()=>{state.diagnosticOrigin=null;showInGraph('resources',resource);}));
  }
  if(policy)parent.append(button('Исправить задачи правила в черновике: '+policy.name,()=>openDiagnosticTarget('policies',policy.id,versionID,'task')));
  for(const layoutID of reason.LayoutIDs||[])if(state.graph?.layouts?.some(x=>x.id===layoutID))parent.append(button('Проверить схему в черновике: '+graphName(g,'layouts',layoutID),()=>openDiagnosticTarget('layouts',layoutID,versionID)));
  parent.append(el('p','Переходы открывают текущий черновик по устойчивому ID. Исторический результат остаётся неизменным.','hint'));
}
function policyScopeText(g,policy){if(policy.resource_scope){const root=policy.resource_scope.root_id;if(state.authority?.config?.enabled&&!state.authority.chief&&!can(state.authority.config,state.session.user.id,resourceArea(state.authority.config,g,root),'view'))return 'Внешняя ветка · показана доступная вам часть';return scopeSummary(g,policy.resource_scope);}const exact=policy.conditions?.find(c=>c.kind==='resource_eq'),category=policy.conditions?.find(c=>c.kind==='category_eq');return exact?'Ресурс «'+graphName(g,'resources',exact.value)+'»':category?'Категория «'+graphName(g,'categories',category.value)+'»':'Ресурсы, подходящие условиям политики';}
function renderRoute(parent,result,g,title){
  const box=el('div','','card route-result');box.append(el('h2',esc(title)));parent.append(box);
  if(!result){box.append(el('div','Результат недоступен.','empty'));return;}
  const context=result.Context||{};
  box.append(el('p',`Дата расчёта: ${esc(context.AvailabilityDate)} · ревизия доступности ${esc(context.AvailabilityVersionID)}`,'hint'));
  if(result.SelectedLayoutID)box.append(el('p',`Выбранная схема: <strong>${esc(graphName(g,'layouts',result.SelectedLayoutID))}</strong>`));
  const technical=el('details',`<summary>Версия и момент расчёта</summary><p>Версия: ${esc(context.ConfigurationVersionID)} · момент ${esc(context.EvaluatedAt)}</p>`,'technical-details');box.append(technical);
  if(result.Reasons?.length){
    box.append(el('span','Маршрут не построен','badge bad'));
    for(const reason of result.Reasons){const message=el('div','','route-reason');message.append(el('p',esc(reason.Message)));const refs=[['resources',reason.ResourceID],['roles',reason.RoleID],['policies',reason.PolicyID]].filter(([,id])=>id).map(([collection,id])=>graphName(g,collection,id));
      if(reason.LayoutIDs?.length)refs.push(...reason.LayoutIDs.map(id=>graphName(g,'layouts',id)));
      message.append(el('p',`${esc(refs.join(' · '))} <span class="hint">${esc(reason.Code)}</span>`));renderReasonActions(message,reason,g,context.ConfigurationVersionID);box.append(message);}
    box.append(el('p','Полного маршрута нет. Найденные по другим правилам задачи не выдаются как частичный маршрут.','hint'));return;
  }
  if(!result.Ready?.length){box.append(el('div','Нет полного маршрута.','empty'));return;}
  box.append(el('span','Готовый маршрут','badge good'));
  const count=result.Ready.reduce((sum,stage)=>sum+(stage.Tasks?.length||0),0);
  box.append(el('p',`${result.Ready.length} этапов · ${count} задач. Следующий этап начинается после завершения всех задач текущего.`,'hint'));
  result.Ready.forEach((stage,index)=>{
    const stageBox=el('section','','route-stage');stageBox.dataset.stage=index+1;stageBox.append(el('h3',`Этап ${index+1} · ${stage.Tasks?.length>1?'задачи параллельно':'одна задача'}`));
    const cards=el('div','','route-tasks');
    for(const task of stage.Tasks||[]){
      const taskBox=el('article','','task');taskBox.dataset.taskId=task.ID;if(g?.policies?.find(p=>p.id===task.PolicyID)?.protected){taskBox.classList.add('protected-common');taskBox.append(el('span',protectedLabel,'protected-badge'));}else taskBox.append(el('span','Обычная политика','badge neutral'));taskBox.append(el('h4',esc(taskRole(task,g))));
      taskBox.append(el('p',esc(graphName(g,'resources',task.ApprovalResourceID)),'task-resource'));
      taskBox.append(el('span',task.Mode==='all'?'Нужны все':'Достаточно одного',`badge ${task.Mode==='all'?'required-all':''}`));
      const origins=replacementOrigins(task,g);if(origins.length)taskBox.append(el('p',`Замена для: ${esc(origins.map(id=>graphName(g,'people',id)).join(', '))}`,'replacement-caption'));
      taskBox.append(el('p',task.ExternalApproval?'Согласующие внешней области · подробности доступны её владельцу':esc((task.CandidateUserIDs||[]).map(id=>graphName(g,'people',id)).join(task.Mode==='all'?' и ':' или ')),'task-candidates'));
      taskBox.append(el('p',`Политика: ${esc(graphName(g,'policies',task.PolicyID))}`,'hint'));const applied=g?.policies?.find(p=>p.id===task.PolicyID);if(applied)taskBox.append(el('p','Область: '+esc(policyScopeText(g,applied)),'hint'));taskBox.append(el('p',`Выполнены условия: ${esc((applied?.conditions||[]).map(c=>conditionText(c,g)).join(' И ')||'Все допустимые заявки')}`,'hint'));
      const evidence=el('details','<summary>Основания выбора кандидатов</summary>','task-evidence');
      for(const candidate of task.Evidence||[]){evidence.append(el('p',`<strong>${esc(graphName(g,'people',candidate.UserID))}</strong>`));for(const path of candidate.Paths||[])evidence.append(el('div',esc(path.map(step=>evidenceText(g,step)).join(' → ')),'path'));}
      if(!task.Evidence?.length)evidence.append(el('p','Основания не переданы сервисом.','hint'));taskBox.append(evidence);cards.append(taskBox);
    }
    stageBox.append(cards);box.append(stageBox);
  });
}
function diffView(parent,check,candidateGraph,activeGraph){
  const box=el('div','','diff');parent.append(box);
  if(check.active_unavailable){box.append(el('strong','Сравнение недоступно'));box.append(el('p',`В активной версии заявка не рассчитывается: ${esc(check.active_unavailable)}`));return;}
  const changes=reviewChanges(check);
  box.append(el('strong',changes.length?'Маршрут изменился':'Маршрут не изменился'));
  const labels={added:'Добавлена задача',removed:'Удалена задача',moved:'Перемещена задача',mode:'Изменено правило согласия',candidates:'Изменены кандидаты',evidence:'Изменены основания',name:'Изменено название задачи'};
  for(const change of changes){
    let text='';const g=change.kind==='removed'?activeGraph:candidateGraph,task=change.task;
    if(change.kind==='initial')text='Первая публикация: активной версии для сравнения нет.';
    else if(change.kind==='readiness')text=`Готовность: ${change.before?'готов':'не разрешён'} → ${change.after?'готов':'не разрешён'}`;
    else if(change.kind==='name'&&!task)text=`Название: ${change.before} → ${change.after}`;
    else if(change.kind==='legacy')text='Старый сохранённый результат: структурная разница не сохранена. Повторите проверку для нового сравнения.';
    else if(change.kind==='layout')text=`Схема: ${graphName(activeGraph,'layouts',change.before)} → ${graphName(candidateGraph,'layouts',change.after)}`;
    else if(change.kind==='reasons')text=`Причины: ${(change.before||[]).map(reason=>reason.Message).join('; ')||'готовый маршрут'} → ${(change.after||[]).map(reason=>reason.Message).join('; ')||'готовый маршрут'}`;
    else {
      text=`${labels[change.kind]} · ${taskRole(task,g)} · ${graphName(g,'resources',task.ApprovalResourceID)} · этап ${change.stage}`;
      if(['added','removed'].includes(change.kind))text+=` · ${task.Mode==='all'?'все':'один'} · ${(task.CandidateUserIDs||[]).map(id=>graphName(g,'people',id)).join(', ')}`;
      if(change.kind==='moved')text+=` (было: этап ${change.from})`;
      if(change.kind==='mode')text+=` · ${change.before==='all'?'все':'один'} → ${task.Mode==='all'?'все':'один'}`;
      if(change.kind==='candidates')text+=` · ${change.before.map(id=>graphName(activeGraph,'people',id)).join(', ')} → ${(task.CandidateUserIDs||[]).map(id=>graphName(candidateGraph,'people',id)).join(', ')}`;
      if(change.kind==='name')text+=` · ${change.before} → ${task.Name}`;
    }
    box.append(el('p',esc(text)));
  }

}

function renderDiagnostics(parent,diagnostics,g){
  const details=el('details','<summary>Почему выбраны эти правила</summary>','rule-diagnostics');parent.append(details);
  if(!diagnostics){details.append(el('p','Диагностика для этого сохранённого расчёта не передана. Повторите произвольную проверку на подготовленной версии.','hint'));return;}
  parent.append(el('p',`Для заявки подошло правил: ${diagnostics.matched_policy_ids?.length||0} · явно исключено задач: ${diagnostics.excluded_task_ids?.length||0}${diagnostics.unplaced_task_ids?.length?' · задач без этапа: '+diagnostics.unplaced_task_ids.length:''}. Подробные основания доступны ниже.`,'diagnostics-summary'));
  const unmatched=el('details','<summary>Прочие неподходящие правила и схемы</summary>','unmatched-diagnostics');details.append(unmatched);
  details.append(el('p','Основано на фактической оценке условий сервисом для этой заявки и этого снимка. Неподходящая политика сама по себе не означает отказ в доступе.','hint'));
  for(const [collection,checks,key] of [['layouts',diagnostics.layout_checks,'layout_id'],['policies',diagnostics.policy_checks,'policy_id']]){
    details.append(el('h3',collection==='layouts'?'Выбор схемы':'Применение политик'));
    for(const check of checks||[]){
      const owner=g?.[collection]?.find(item=>item.id===check[key]),failed=check.failed_conditions||[];
      const replacers=collection==='layouts'?(g.layouts||[]).filter(layout=>diagnostics.matched_layout_ids?.includes(layout.id)&&layout.replaces_layout_ids?.includes(check[key])):[];
      const status=failed.length?'Условия не выполнены':check.scope_reason?'Ресурс вне области':collection==='layouts'?(check[key]===diagnostics.selected_layout_id?'Выбран':replacers.length?'Заменён явно':diagnostics.layout_status==='ambiguous'?'Подходит · неоднозначный выбор':'Подходит · не выбран'):'Условия выполнены';
      const row=el('div','','diagnostic-row');row.append(el('strong',esc(owner?.name||check[key])),el('span',esc(status),`badge ${failed.length||check.scope_reason?'neutral':collection==='layouts'&&check[key]!==diagnostics.selected_layout_id?'warn':'good'}`));
      if(check.scope_reason)row.append(el('p',esc(scopeReasonLabels[check.scope_reason]||check.scope_reason)));
      if(owner?.resource_scope)row.append(el('p',esc(scopeSummary(g,owner.resource_scope)),'hint'));
      for(const failure of failed){const reason=failure.reason==='attribute_missing'?'На ресурсе отсутствует значение атрибута':failure.reason==='condition_false'?'Условие не выполнено':`Причина сервиса: ${failure.reason}`;row.append(el('p',`${esc(conditionText(owner?.conditions?.[failure.index],g))} — ${esc(reason)}`));}
      if(!failed.length&&!check.scope_reason&&replacers.length)row.append(el('p',`Явная замена: ${esc(replacers.map(layout=>layout.name).join(', '))}`));
      (failed.length||check.scope_reason?unmatched:details).append(row);
    }
  }
  if(diagnostics.excluded_task_ids?.length){details.append(el('h3','Исключённые задачи'));for(const id of diagnostics.excluded_task_ids){const policy=g.policies?.find(policy=>policy.tasks?.some(task=>task.id===id));const task=policy?.tasks.find(task=>task.id===id);const sources=g.policies?.filter(policy=>diagnostics.matched_policy_ids?.includes(policy.id)&&policy.exclude_task_ids?.includes(id)).map(policy=>policy.name+(policy.exception_reason?' · причина: '+policy.exception_reason:''))||[];details.append(el('p',`${esc(task?configuredTaskLabel(policy,task,g):id)} · явное исключение: ${esc(sources.join(', '))}`));}}
  if(diagnostics.unplaced_task_ids?.length){details.append(el('h3','Задачи без позиции в выбранной схеме'));for(const id of diagnostics.unplaced_task_ids){const policy=g.policies?.find(policy=>policy.tasks?.some(task=>task.id===id));details.append(el('p',esc(policy?configuredTaskLabel(policy,policy.tasks.find(task=>task.id===id),g):id)));if(policy&&state.graph?.policies?.some(p=>p.id===policy.id))details.append(button('Исправить размещение: '+policy.name,()=>openDiagnosticTarget('policies',policy.id,state.prepared?.graph===g?state.prepared.version_id:'сохранённый результат','task')));}}
}
async function loadPrepared(versionID){
  const epoch=draftEpoch,run=++preparedRun;setBusy(true);
  try{const data=await api(`/admin/versions/${encodeURIComponent(versionID)}`);if(epoch!==draftEpoch||run!==preparedRun)return;usePrepared(data);render();message(`Открыта подготовленная версия ${versionID}. Источник: ${data.source?.draft_id||'не указан'}, ревизия ${data.source?.draft_revision||'не указана'}.`);}
  catch(err){if(epoch===draftEpoch&&run===preparedRun)message(err.message,'error');}
  finally{if(epoch===draftEpoch&&run===preparedRun)setBusy(false);}
}
async function prepareDraft(){
  if(routeResearch.snapshot.pending)routeResearch.clear();
  if(!state.draft||state.dirty||savePending){message('Сначала сохраните валидный черновик.');return;}
  const epoch=draftEpoch,draftID=state.draft.id,revision=state.draft.revision,run=++preparedRun;setBusy(true);
  try{const prepared=await send('/admin/prepare','POST',{version_id:id('version'),draft_id:draftID,expected_revision:revision});
    const data=await api(`/admin/versions/${encodeURIComponent(prepared.version_id)}`);
    if(epoch!==draftEpoch||run!==preparedRun)return;
    usePrepared(data);state.preview=null;state.previewFreshness=null;render();
    message(`Подготовлена версия из ревизии ${revision}. Черновик пока не опубликован.${state.dirty?' Более поздние правки в форме не входят в этот снимок.':''}`);
  }catch(err){if(epoch===draftEpoch&&run===preparedRun)message(`Подготовка не выполнена: ${err.message}`);}
  finally{if(epoch===draftEpoch&&run===preparedRun)setBusy(false);}
}
function changeTestRequest(key, value) {
  state.testRequest[key] = value;state.testExpectation=null;
  state.testRevision++;
  clearMessage();
  state.testCompatibility=requestCompatibility(state.testRequest,state.testVirtualIDs||[],state.prepared?.graph||graph());
  state.testErrors={...state.testCompatibility};
  state.testFailure = '';
  state.testChanged = true;
  updateTestFeedback();
}
function updateTestFeedback() {
  const feedback = $('#test-feedback');
  if (!feedback) return;
  feedback.replaceChildren();
  for (const input of document.querySelectorAll('[data-test-field]')) {
    const error = state.testErrors[input.dataset.testField];
    input.setAttribute('aria-invalid', String(!!error));
    const errorNode = document.getElementById(input.getAttribute('aria-describedby'));
    if (errorNode) errorNode.textContent = error || '';
  }
  const calculate = $('#calculate-test');
  calculate.disabled = state.testPending || (calculate.dataset.editorCalculation==='true'&&!preparedMatchesDraft());
  calculate.textContent = state.testPending ? 'Расчёт…' : 'Рассчитать';
  if(state.testErrors.expectation)feedback.append(el('p',esc(state.testErrors.expectation),'field-error'));
  if(state.testErrors.virtual_absent_user_ids)feedback.append(el('p',esc(state.testErrors.virtual_absent_user_ids),'field-error'));
  if (state.testFailure) feedback.append(el('p', esc(state.testFailure), 'field-error'));
  else if (state.testChanged) feedback.append(el('p', 'Параметры изменились — требуется новый расчёт.', 'hint'));
  if (!state.testResult) return;
  // A result belongs to its submitted request, not to whatever is now in the form.
  const snapshot = state.testResult;
  if(snapshot.expectation){const expected=snapshot.expectation,comparison=compareScenarioExpectation(expected,snapshot.result);feedback.append(el('p',esc(`Независимое ожидание: ${expected.note}. ${state.testChanged||state.testPending||state.testFailure?'Требуется новый расчёт.':comparison.text}`),'expectation-summary'));}
  const box = el('div', '', 'card');
  const request = snapshot.request;
  box.append(el('h2', 'Результат произвольной проверки'));if(snapshot.source)box.append(el('p',`Источник: ${esc(snapshot.source.draft_id)} · ревизия ${snapshot.source.draft_revision} · подготовленная версия ${esc(snapshot.versionID)}.`,'hint'));if(snapshot.virtualIDs?.length)box.append(el('p','Виртуально отсутствуют: '+esc(snapshot.virtualIDs.map(id=>graphName(snapshot.graph,'people',id)).join(', '))+'; записи отсутствий не менялись.','order-warning'));
  box.append(el('p', `Проверенная заявка: получатель ${esc(graphName(snapshot.graph,'people',request.requester_id))} · ресурс ${esc(graphName(snapshot.graph,'resources',request.resource_id))} · доступ ${esc(availableAccessTypes(snapshot.graph,request.resource_id).find(x=>x.id===request.access_type_id)?.name||request.access_type_id)}`));
  box.append(el('p', `Срок: ${request.duration_days===undefined?'не указан':request.duration_days+' дней'} · код цели: ${esc(request.purpose||'не указан')}`));
  if (state.testChanged || state.testFailure || state.testPending || (['layouts','policies'].includes(state.page)&&!preparedMatchesDraft())) {
    box.append(el('span', 'Предыдущий результат · не относится к текущей проверке', 'badge warn'));
    const details = el('details', '<summary>Показать предыдущий маршрут</summary>');
    renderRoute(details, snapshot.result, snapshot.graph, 'Предыдущий расчёт');
    box.append(details);
  } else {
    const openLayout=state.page==='layouts'?state.selected.layouts:state.page==='policies'?currentRouteView(names('policies').find(p=>p.id===state.selected.policies)||{id:''},'policies').layoutID:'';
    if(openLayout&&snapshot.result.SelectedLayoutID&&openLayout!==snapshot.result.SelectedLayoutID)box.append(el('p','Движок выбрал другую схему по условиям и явным заменам: '+esc(graphName(snapshot.graph,'layouts',snapshot.result.SelectedLayoutID))+'. Открытая схема не навязывается расчёту.','order-warning'));
    renderRoute(box, snapshot.result, snapshot.graph, 'Рассчитанный маршрут');
    renderDiagnostics(box,snapshot.diagnostics,snapshot.graph);
  }
  feedback.append(box);
}
function testField(input, key) {
  input.dataset.testField = key;
  const error = el('small', '', 'field-error');
  error.id = `test-error-${key}`;
  error.setAttribute('aria-live', 'polite');
  input.setAttribute('aria-describedby', error.id);
  input.closest('.field').append(error);
  return input;
}
function renderTestForm(root,{editor=false}={}) {
  const test = el('div', '<h2>2. Произвольная проверочная заявка</h2><p class="hint">Расчёт выполняется на указанной подготовленной версии. Изменение полей требует нового расчёта.</p>', 'card');
  const fields=el('div','','request-fields');test.append(fields);
  const g = editor?graph():state.prepared.graph;
  const req = state.testRequest ||= initialTestRequest(g);
  testField(select(fields, 'Получатель доступа', req.requester_id, g.people||[], value=>changeTestRequest('requester_id',value), {draft:false,sourceGraph:g}), 'requester_id');
  const resourceInput = select(fields, 'Ресурс', req.resource_id, (g.resources||[]).filter(x=>x.requestable), value=>{
    changeTestRequest('resource_id',value);
    const types = availableAccessTypes(g,value);
    req.access_type_id = types[0]?.id || '';
    accessInput.replaceChildren(...types.map(x=>new Option(x.name,x.id)));
    accessInput.value = req.access_type_id;
    state.testCompatibility=requestCompatibility(req,state.testVirtualIDs||[],g);state.testErrors={...state.testCompatibility};updateTestFeedback();
  }, {draft:false,sourceGraph:g});
  testField(resourceInput, 'resource_id');
  const accessInput = testField(select(fields, 'Вид доступа', req.access_type_id, availableAccessTypes(g,req.resource_id), value=>changeTestRequest('access_type_id',value), {draft:false}), 'access_type_id');
  testField(field(fields, 'Код цели (если указан)', req.purpose, value=>changeTestRequest('purpose',value), {draft:false}), 'purpose');
  const duration = testField(field(fields, 'Срок, дней (пусто — не указан)', req.duration_days, value=>changeTestRequest('duration_days',value), {type:'text',draft:false}), 'duration_days');
  duration.inputMode = 'numeric';
  const calculate = button('Рассчитать', arbitraryTest, 'action');
  calculate.id = 'calculate-test';calculate.dataset.editorCalculation=String(editor);
  test.append(calculate);
  const virtualIDs=state.testVirtualIDs||=[];
  const virtual=select(test,'Виртуально отсутствует (без записи отпуска)','',(g.people||[]).filter(p=>!virtualIDs.includes(p.id)),value=>{
    if(!value)return;if(virtualIDs.length>=32){message('Можно выбрать не более 32 виртуально отсутствующих.');return;}
    virtualIDs.push(value);changeTestRequest('virtual_absent_user_ids', [...virtualIDs]);render();
  },{draft:false,empty:true,sourceGraph:g});virtual.disabled=virtualIDs.length>=32;
  virtual.closest('.field').append(el('small',`Выбрано ${virtualIDs.length} из 32. Подтверждённые отсутствия тоже учитываются; реальные периоды не меняются.`,'hint'));
  for(const personID of virtualIDs){const row=el('div','','row virtual-absence');row.append(el('span',esc(graphName(g,'people',personID))),button('Убрать виртуальное отсутствие: '+graphName(g,'people',personID),()=>{state.testVirtualIDs=virtualIDs.filter(x=>x!==personID);changeTestRequest('virtual_absent_user_ids',[...state.testVirtualIDs]);render();}));test.append(row);}
  const samples=el('details','<summary>Быстрые заявки на границах условий</summary>');
  const sampleActions=el('div','','row');for(const sample of quickRequests(g,req.resource_id,req.access_type_id))sampleActions.append(button(sample.label,()=>{changeTestRequest('duration_days',sample.duration_days);changeTestRequest('purpose',sample.purpose);render()}));samples.append(sampleActions);test.append(samples);
  root.append(test);
  const feedback = el('div');
  feedback.id = 'test-feedback';
  root.append(feedback);
  updateTestFeedback();
}
async function arbitraryTest() {
  if (!state.prepared || state.testPending) return;
  if(['layouts','policies'].includes(state.page)&&!preparedMatchesDraft()){state.testFailure='Подготовленный источник устарел. Сохраните и подготовьте весь текущий черновик.';updateTestFeedback();return;}
  const {request, errors} = buildTestRequest(state.testRequest,state.prepared.graph);
  state.testErrors = {...errors,...requestCompatibility(state.testRequest,state.testVirtualIDs||[],state.prepared.graph),...(state.testExpectation?scenarioCompatibility({request:state.testRequest,virtual_ids:state.testVirtualIDs||[],expectation:state.testExpectation},state.prepared.graph):{})};
  if (!request||Object.keys(state.testErrors).length) {
    state.testFailure = 'Проверьте отмеченные поля. Заявка не отправлена.';
    updateTestFeedback();
    document.querySelector('[data-test-field][aria-invalid="true"]')?.focus();
    return;
  }
  const prepared = state.prepared;
  const virtualIDs=[...(state.testVirtualIDs||[])];
  const expectation=state.testExpectation?clone(state.testExpectation):null;
  const revision = state.testRevision;
  const runID = ++state.testRunID;
  state.testPending = true;
  state.testFailure = '';
  clearMessage();
  updateTestFeedback();
  try {
    if(['layouts','policies'].includes(state.page)){
      const saved=await api(`/admin/drafts/${encodeURIComponent(state.draft.id)}`);
      if(runID!==state.testRunID||revision!==state.testRevision)return;
      if(saved.revision!==prepared.source?.draft_revision){state.editorSourceStale=true;state.testChanged=true;state.testFailure='Серверная ревизия черновика изменилась. Источник расчёта устарел; перечитайте изменения и подготовьте новую ревизию.';return;}
    }
    const data = await send(`/admin/versions/${encodeURIComponent(prepared.version_id)}/calculate`, 'POST', {...request,virtual_absent_user_ids:virtualIDs});
    if (runID!==state.testRunID || revision!==state.testRevision) return;
    state.testResult = {virtualIDs,expectation,request:clone(request),result:data.result,diagnostics:data.diagnostics,graph:prepared.graph,source:prepared.source,versionID:prepared.version_id};
    state.testChanged = false;
    message('Произвольная проверка рассчитана на подготовленном снимке. Она не входит в обязательный набор и не разрешает публикацию.');
  } catch (err) {
    if (runID!==state.testRunID || revision!==state.testRevision) return;
    state.testFailure = `Расчёт не выполнен: ${err.message}`;
  } finally {
    if (runID===state.testRunID) {
      state.testPending = false;
      updateTestFeedback();
    }
  }
}
async function createPreview(){if(!state.prepared){message('Сначала подготовьте версию.');return}setBusy(true);try{const data=await send('/admin/previews','POST',{candidate_version_id:state.prepared.version_id});await loadPreview(data.id);message(`Сохранён предпросмотр ${data.id}. Публикация требует отдельного подтверждения.`)}catch(err){message(`Обязательная проверка не завершена: ${err.message}`)}finally{setBusy(false)}}
async function loadPreview(reviewID){const epoch=draftEpoch,run=++preparedRun;setBusy(true);try{const preview=await api(`/admin/previews/${encodeURIComponent(reviewID)}`);const candidate=await api(`/admin/versions/${encodeURIComponent(preview.candidate_version_id)}`);let active=null;if(preview.base_active_id)active=await api(`/admin/versions/${encodeURIComponent(preview.base_active_id)}`);let sourceRevision=null;if(preview.draft_id){try{sourceRevision=(await api(`/admin/drafts/${encodeURIComponent(preview.draft_id)}`)).revision}catch{}}const freshness=await api(`/admin/previews/${encodeURIComponent(reviewID)}/freshness`);if(epoch!==draftEpoch||run!==preparedRun)return;state.previewFreshness=freshness;state.preview=preview;state.previewGraphs={candidate:candidate.graph,active:active?.graph};state.reviewSourceRevision=sourceRevision;localStorage.setItem('previewID',reviewID);usePrepared(candidate);render();}catch(err){if(epoch===draftEpoch&&run===preparedRun)message(err.message,'error')}finally{if(epoch===draftEpoch&&run===preparedRun)setBusy(false)}}
async function publishPreview(){const p=state.preview;if(!p||!p.passed||p.published_at)return;if(state.dirty||state.reviewSourceRevision!==p.draft_revision){message('Предпросмотр относится к другой ревизии. Сохраните изменения, подготовьте и проверьте новую версию.');return}if(!await confirmAction('Публикация проверенного снимка',[
 `Версия ${p.candidate_version_id}. Черновик ${p.draft_id}, ревизия ${p.draft_revision}.`,
 `Обязательные проверки: ${(p.cases||[]).filter(check=>check.passed).length} из ${p.cases?.length||0}.`,
 `Предпросмотр ${p.id}. Активная база: ${p.base_active_id||'первая публикация'}.`,
 'Следующие рабочие расчёты будут использовать этот снимок. Сервер повторно проверит его актуальность.'
 ],'Опубликовать снимок'))return;setBusy(true);try{await send('/admin/publish','POST',{review_id:p.id,approved_result_sha256:p.result_sha256});state.impact.report=null;await loadPreview(p.id);message('Версия опубликована. Следующие рабочие gRPC расчёты используют её.')}catch(err){message(`Публикация отклонена сервером: ${err.message}. Подготовьте или проверьте версию заново, затем подтвердите явно.`)}finally{setBusy(false)}}
function roleReviewFingerprint(){return JSON.stringify({facts:roleFingerprint(graph(),{conditions:[]},'target'),policies:names('policies').filter(p=>p.tasks?.length).map(p=>({id:p.id,tasks:p.tasks,conditions:p.conditions,scope:p.resource_scope}))});}
function refreshRoleReviewStatus(){const status=document.querySelector('[data-role-review-status]');if(status&&state.roleReview?.fingerprint!==roleReviewFingerprint())status.textContent='Назначения изменились. Прежний обзор устарел; повторите проверку.';}
function renderRoleReview(parent){
 if(!state.draft)return;
 const box=el('details','<summary>Назначения согласующих перед подготовкой</summary>','role-review');box.append(el('p','Дополнительная проверка исходных назначений. Условия заявки, исключения задач, доступность и итоговый маршрут проверяются расчётом. Эта проверка не меняет шлюз публикации.','hint'));
 const status=el('p');status.dataset.roleReviewStatus='';status.setAttribute('role','status');box.append(status);
 const content=el('div');box.append(content);parent.append(box);
 function draw(){
  const review=state.roleReview, fresh=review?.fingerprint===roleReviewFingerprint();content.replaceChildren();
  status.textContent=!review?'Обзор ещё не выполнен.':!fresh?'Обзор устарел. Повторите проверку.':review.pending?'Проверяем назначения…':`Проверено источников правил: ${review.reports.length}${review.complete?'':' · обзор неполный'}. Наличие назначений не гарантирует готовый маршрут.`;
  if(!fresh)return;
  for(const item of review.reports){const policy=names('policies').find(p=>p.id===item.policyID);if(!policy)continue;const row=el('div','','subcard');row.append(el('strong',esc(policy.name+' · '+(item.source==='target'?'целевой ресурс':'использующие системы'))));
   if(item.error)row.append(el('p',esc('Не проверено: '+item.error),'order-warning'));
   else for(const task of policy.tasks.filter(t=>t.source===item.source)){const coverage=item.report.roles.find(r=>r.id===task.role_id),stateName=roleState(item.report,task.role_id);row.append(el('p',esc(`${name('roles',task.role_id)}: ${item.report.complete&&coverage?`${coverage.covered_targets} из ${item.report.target_count} ресурсов`: 'не установлено'} · ${stateName==='all'?'назначения есть':stateName==='no_area'?'нет текущей области':'проверьте пробелы'}`),stateName==='all'?'hint':'order-warning'));}
   row.append(button('Проверить и исправить правило: '+policy.name,()=>openEntity('policies',policy.id)));content.append(row);
  }
 }
 box.append(button('Проверить назначения правил',async()=>{
  const fingerprint=roleReviewFingerprint(),epoch=draftEpoch,items=names('policies').filter(p=>p.tasks?.length).flatMap(p=>[...new Set(p.tasks.map(t=>t.source))].map(source=>({policy:p,source}))),review={fingerprint,pending:true,complete:items.length<=32,reports:[]};state.roleReview=review;draw();
  // Bound this manual overview; specific rules remain independently inspectable.
  for(const item of items.slice(0,32)){
   try{const report=await roleResearch.load(item.policy,item.source);if(epoch!==draftEpoch||state.roleReview!==review||fingerprint!==roleReviewFingerprint())return;review.reports.push({policyID:item.policy.id,source:item.source,report});review.complete&&=report.complete;}catch(error){review.complete=false;review.reports.push({policyID:item.policy.id,source:item.source,error:error.message});}
   if(!box.isConnected||epoch!==draftEpoch||fingerprint!==roleReviewFingerprint()){review.pending=false;return;}draw();
  }
  review.pending=false;draw();
 }));draw();
}


function selectProblemTest(resourceID){
 const g=state.prepared.graph;
 state.testRequest||=initialTestRequest(g);
 changeTestRequest('resource_id',resourceID);
 changeTestRequest('access_type_id',availableAccessTypes(g,resourceID)[0]?.id||'');
 state.testVirtualIDs=[];state.testCompatibility=requestCompatibility(state.testRequest,[],g);state.testErrors={...state.testCompatibility};
}
function openProblemTest(resourceID){
 const current=state.prepared&&!state.dirty&&state.prepared.source?.draft_id===state.draft?.id&&state.prepared.source?.draft_revision===state.draft?.revision;
 if(current){selectProblemTest(resourceID);state.pendingProblemResource=null;}else state.pendingProblemResource=resourceID;
 nav('review');
 if(current){document.querySelector('[data-test-field=resource_id]')?.focus();message('Ресурс выбран на актуальном подготовленном снимке. Укажите получателя и параметры, затем выполните расчёт.');}
 else message('Ресурс для заявки запомнен. Сохраните черновик и подготовьте актуальную ревизию.');
}

function renderReview(root){root.innerHTML=heading('Проверки','Проверьте заявку и примеры, затем изучите изменения. Обязательный итог фиксируется для точной версии; публикация проходит через PR.');mountAreaUpdates(root,{state,api});const action=el('div','','card');action.append(el('h2','1. Подготовка снимка'));action.append(el('p',state.draft?`Черновик ${esc(state.draft.id)} · ревизия ${state.draft.revision}${state.dirty?' · несохранённые изменения':''}`:'Черновик не открыт.'));action.append(button('Подготовить сохранённую ревизию',prepareDraft,'action'));if(state.prepared)action.append(el('p',`Подготовленная версия <strong>${esc(state.prepared.version_id)}</strong> · источник ${esc(state.prepared.source?.draft_id||'не указан')} · ревизия ${esc(state.prepared.source?.draft_revision||'не указана')}`));root.append(action);renderChangeSummary(action);renderRoleReview(action);
  if(state.draft)problemWorkspace=mountProblemWorkspace(root,{state,getGraph:graph,getBefore:()=>state.draft.graph,identity:()=>draftEpoch+':'+state.draft.id,send,onEdit:(collection,entityID,problem)=>{state.problemReturn=true;if(collection==='resources'&&problem.role_id)state.roleReturn={policyID:problem.policy_id,taskID:problem.task_id,roleID:problem.role_id};openEntity(collection,entityID);},onTest:openProblemTest});
  if(state.pendingProblemResource)root.append(el('p','Для проверки выбранного ресурса сохраните изменения и подготовьте актуальную ревизию. Выбор ресурса сохранён.','order-warning'));
  if(state.prepared){renderTestForm(root);mountSharedScenarios(root,{state,api,send,render,message,changeTestRequest,renderRoute});impactWorkspace=mountImpactWorkspace(root,{state:state.impact,prepared:state.prepared,draft:state.draft,dirty:state.dirty,api,send,renderRoute,renderDiagnostics,diffView,onIDChange:value=>{state.impact.reportID=value;syncRoute();localStorage.setItem('impactID',value)},onEdit:(collection,id)=>{state.selected[collection]=id;nav(collection)},scoped:!!state.authority?.config?.enabled&&!state.authority.chief});}
  const required=el('div','<h2>Обязательная проверка</h2><p class="hint">Сервис проверит сохранённый набор заявок и сравнит маршруты с закреплённой активной базой. Изменение готового маршрута само по себе публикацию не блокирует.</p>','card');const create=button('Проверить и сохранить результат',createPreview,'action');create.disabled=!state.prepared;required.append(create);root.append(required);
  const history=el('details','<summary>История и открытие сохранённого предпросмотра</summary>','card review-history');
  const input=document.createElement('input');input.placeholder='ID предпросмотра';input.setAttribute('aria-label','ID предпросмотра');input.value=state.preview?.id||'';const open=el('div','','row');open.append(input,button('Открыть',()=>loadPreview(input.value)));history.append(open);const list=el('div','<p class="muted">Откройте историю для загрузки.</p>');history.append(list);root.append(history);
  const loadHistory=async()=>{
    try{state.previewHistoryPending||=api('/admin/previews');const data=await state.previewHistoryPending;state.previewHistory=data;if(!list.isConnected)return;list.replaceChildren();if(!data.previews.length)list.append(el('div','Пока нет сохранённых результатов.','empty'));for(const x of data.previews){const row=el('div',`Версия ${esc(x.candidate_version_id)} · <span class="badge ${x.passed?'good':'bad'}">${x.passed?'проверки пройдены':'есть ошибки'}</span>`,'subcard');row.append(button('Открыть',()=>loadPreview(x.id)));list.append(row)}}catch(err){message(err.message,'error')}finally{state.previewHistoryPending=null;}
  };
  history.addEventListener('toggle',()=>{if(history.open)loadHistory();});

  if(state.preview)renderPreview(root,state.preview);
}
function renderPreview(root,p,proposal=null){
  const candidateGraph=proposal?.graph||state.previewGraphs.candidate,activeGraph=proposal?.base_graph||state.previewGraphs.active,cases=p.cases||[];
  const changed=cases.filter(check=>check.active_unavailable||reviewChanges(check).length).length;
  const box=el('section','','card preview-results');box.append(el('h2',proposal?'Итог обязательных проверок PR':'Результат обязательной проверки'));
  box.append(el('span',p.passed?'Обязательные проверки пройдены':'Обязательные проверки не пройдены',`badge ${p.passed?'good':'bad'}`));
  const totals=checkSummary(p);for(const line of summaryLines(p))box.append(el('p',esc(line),'review-totals'));
  box.append(el('p',`${proposal?'Проверенный кандидат PR':`Снимок из ревизии ${esc(p.draft_revision)}`} · дата ${esc(p.availability_date)} · ревизия доступности ${esc(p.availability_revision)}`,'hint'));
  for(const check of cases){
    const entry=el('details','','review-case');entry.dataset.caseId=check.id;entry.open=!check.passed;
    const summary=el('summary',`<span>${esc(check.id)}</span><span class="hint">${check.expected_route?.mode==='exact'?'Точный маршрут':check.expected_route?'Частичные свойства':'Только готовность/причина'}</span><span class="badge ${check.passed?'good':'bad'}">${check.passed?'Ожидание выполнено':'Ошибка проверки'}</span><span class="hint">${check.active_unavailable?'Сравнение недоступно':reviewChanges(check).length?'Есть изменения':'Без изменений'}</span>`);entry.append(summary);
    entry.append(el('p',`Ожидается: ${check.expected==='ready'?'готовый маршрут':'маршрут не построен'}${check.expected_reason_code?' · '+esc(check.expected_reason_code):''}`));
    diffView(entry,check,candidateGraph,activeGraph);
    const comparison=el('div','','split route-comparison');renderRoute(comparison,check.candidate,candidateGraph,'Подготовленная версия');if(check.active)renderRoute(comparison,check.active,activeGraph,'Активная версия');entry.append(comparison);box.append(entry);
  }
  root.append(box);
  if(proposal)return;
  const publication=el('section','','card publication-summary');publication.append(el('h2','Итог публикации'));
  publication.append(el('p',`Будет применён <strong>снимок ревизии ${esc(p.draft_revision)}</strong> черновика ${esc(p.draft_id)}. Проверено ${totals.global.total} обязательных заявок всей системы; видимых результатов с изменениями: ${totals.visible.changed}.`));
  publication.append(el('p',`Версия: <strong>${esc(p.candidate_version_id)}</strong> · активная база: ${esc(p.base_active_id||'нет')}`,'hint'));
  const technical=el('details',`<summary>Данные сохранённого подтверждения</summary><p>ID предпросмотра: ${esc(p.id)}</p><p>Хеш результата: <code>${esc(p.result_sha256)}</code></p><p>Момент расчёта: ${esc(p.evaluated_at)}</p>`,'technical-details');publication.append(technical);
  let blocked='';if(p.published_at)blocked=`Опубликовано ${p.published_at}`;else if(!p.passed)blocked='Исправьте ошибки обязательных проверок и создайте новый предпросмотр.';else if(state.dirty)blocked='Есть несохранённые изменения. Сохраните, подготовьте и проверьте новую ревизию.';else if(state.reviewSourceRevision!==p.draft_revision)blocked=`Черновик уже на ревизии ${state.reviewSourceRevision??'недоступной'}. Этот предпросмотр относится к старой ревизии; подготовьте и проверьте её заново.`;
  if(!blocked&&!p.published_at){if(!state.previewFreshness)blocked='Проверьте актуальность обязательного предпросмотра.';else if(state.previewFreshness.stale_reasons?.length)blocked='Предпросмотр устарел: '+state.previewFreshness.stale_reasons.map(code=>staleLabels[code]||code).join('; ')+'. Создайте новый предпросмотр.';}
  publication.append(button('Проверить актуальность предпросмотра',()=>loadPreview(p.id)));
  if(blocked)publication.append(el('p',esc(blocked),p.published_at?'badge good':'order-warning'));
  publication.append(el('p','Публикация переключит конфигурацию для следующих рабочих расчётов. Произвольная проверка не заменяет обязательный набор.','hint'));
  const publish=button('Я проверил результат · опубликовать именно этот предпросмотр',publishPreview,'action');publish.disabled=!!blocked;if(state.session?.enabled){publication.append(el('p','Этот предпросмотр помогает исследованию. Применение доступно только в отдельном PR.'));if(state.draft)publication.append(button('Отправить черновик на рассмотрение',submitProposal,'action'));}else publication.append(publish);root.append(publication);
  const human=el('section','<h2>Передача на человеческое ревью</h2><p>Коллега получает сохранённые условия, задачи, маршруты до/после и ID предпросмотра. Для принятия PR нужны независимые одобрения затронутых областей; автор не принимает собственное предложение.</p>','card');
  const link=el('a','Открыть ссылку на этот предпросмотр');link.href=workspaceURL({...currentRoute(),page:'review',preview:p.id});human.append(link);
  human.append(button('Скачать комплект для ревью',async()=>{try{const analysis=state.impact?.report;const compatible=analysis&&analysis.candidate_version_id===p.candidate_version_id&&analysis.base_version_id===p.base_active_id&&analysis.availability_revision===p.availability_revision&&analysis.availability_date===p.availability_date;const bundle=await api(`/admin/previews/${encodeURIComponent(p.id)}/bundle${compatible?'?impact_id='+encodeURIComponent(analysis.id):''}`);const url=URL.createObjectURL(new Blob([JSON.stringify(bundle,null,2)],{type:'application/json'}));const a=document.createElement('a');a.href=url;a.download=`pbac-review-${p.id}.json`;a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);message(compatible?'Комплект содержит обязательный предпросмотр и выбранный анализ последствий.':'Комплект содержит обязательный предпросмотр. Подходящий анализ последствий не выбран.');}catch(err){message('Комплект не создан: '+err.message,'error')}}));root.append(human);
}

function absenceIsDirty() {
  return !!state.absEditing && !sameAbsenceValues(state.absEditing,state.absBaseline);
}
function beginAbsence(record=null) {
  const now = new Date();
  const today = `${now.getFullYear()}-${String(now.getMonth()+1).padStart(2,'0')}-${String(now.getDate()).padStart(2,'0')}`;
  state.absEditing = record ? clone(record) : {
    person_id:state.absActiveGraph?.people?.[0]?.id||'', starts_on:today, ends_on:today
  };
  state.absBaseline = clone(state.absEditing);
  state.absSaved = record ? clone(record) : null;
  state.absError = '';
}
async function switchAbsence(record=null) {
  if (state.absPending) return;
  if (absenceIsDirty() && !await confirmAction('Отбросить правки периода?', [
    'В этом периоде есть несохранённые изменения. Сохранённые и подтверждённые периоды останутся прежними.'
  ], 'Отбросить правки')) return;
  try {
    const current = record ? await api(`/admin/absence-drafts/${encodeURIComponent(record.id)}`) : null;
    beginAbsence(current);
    render();
  } catch (err) {message(`Не удалось открыть период: ${err.message}. Текущий ввод сохранён.`);}
}
function canConfirmAbsence() {
  const d = state.absEditing, saved = state.absSaved;
  return !!saved && d?.id===saved.id && d.revision===saved.revision && !absenceIsDirty() && !state.absPending;
}
function updateAbsenceFeedback() {
  const editor = $('#absence-editor');
  if (!editor || !$('#absence-state')) return;
  const dirty = absenceIsDirty();
  const saved = !!state.absSaved;
  $('#absence-state').textContent = dirty ? 'Не сохранено' : saved ? 'Сохранённая ревизия '+state.absSaved.revision : 'Новый период · ещё не сохранён';
  $('#absence-state').className = `badge ${dirty||!saved?'warn':'good'}`;
  $('#absence-confirm-hint').textContent = dirty ? 'Сначала сохраните изменения. Подтверждение применяет только сохранённую ревизию.' : saved ? 'Подтверждение отдельно применит сохранённые данные к следующим расчётам.' : 'Сохраните период, затем подтвердите его отдельно.';
  $('#absence-return-date').textContent = 'Первый день доступности после периода: '+nextDay(state.absEditing.ends_on);
  $('#absence-error').textContent = state.absError || '';
  $('#save-absence').disabled = state.absPending;
  $('#new-absence').disabled = state.absPending;
  const confirm = $('#confirm-absence');
  if (confirm) confirm.disabled = !canConfirmAbsence();
  for (const input of editor.querySelectorAll('input,select')) input.disabled = state.absPending;
}
function changeAbsence(key,value) {
  state.absEditing[key] = value;
  state.absError = '';
  updateAbsenceFeedback();
}
function validateAbsence(record) {
  if (!state.absActiveGraph?.people?.some(p=>p.id===record.person_id)) return 'Выберите человека из опубликованного каталога.';
  if (!record.starts_on || !record.ends_on) return 'Укажите первый и последний день отсутствия.';
  if (record.ends_on<record.starts_on) return 'Последний день отсутствия не может быть раньше первого.';
  return '';
}
async function saveAbsence() {
  if (state.absPending) return;
  const draft = clone(state.absEditing);
  const error = validateAbsence(draft);
  if (error) {state.absError=error;updateAbsenceFeedback();return;}
  state.absPending = true;
  state.absError = '';
  updateAbsenceFeedback();
  try {
    const values = absenceValues(draft);
    const saved = draft.id
      ? await send(`/admin/absence-drafts/${encodeURIComponent(draft.id)}`, 'PUT', {expected_revision:draft.revision,...values})
      : await send('/admin/absence-drafts', 'POST', {id:id('absence'),...values});
    beginAbsence(saved);
    await refreshAbsences();
    message('Черновик отсутствия сохранён. Доступность не изменена.');
  } catch (err) {
    state.absError = err.status===409
      ? 'Этот период уже изменён в другом окне. Ваш ввод сохранён здесь; откройте серверный черновик из списка, чтобы сравнить и повторить правки.'
      : `Черновик не сохранён: ${err.message}`;
  } finally {
    state.absPending = false;
    updateAbsenceFeedback();
  }
}
async function confirmAbsence() {
  if (!canConfirmAbsence()) return;
  // The dialog and POST are built from the same saved snapshot. A concurrent
  // server edit is rejected by expected_revision rather than silently applied.
  const saved = clone(state.absSaved);
  if (!await confirmAction('Подтвердить сохранённое отсутствие?', [
    `Человек: ${graphName(state.absActiveGraph,'people',saved.person_id)}`,
    `Отсутствие: ${saved.starts_on} — ${saved.ends_on}, обе даты включительно.`,
    `Первый день доступности: ${nextDay(saved.ends_on)}.`,
    `Сохранённая ревизия: ${saved.revision}. Подтверждение сразу повлияет на следующие расчёты.`
  ], 'Подтвердить период')) return;
  if (!canConfirmAbsence() || state.absSaved.id!==saved.id || state.absSaved.revision!==saved.revision) return;
  state.absPending = true;
  updateAbsenceFeedback();
  try {
    await send(`/admin/absence-drafts/${encodeURIComponent(saved.id)}/confirm`, 'POST', {expected_revision:saved.revision});
    beginAbsence();
    await refreshAbsences();
    message('Период подтверждён; ревизия доступности увеличена.');
  } catch (err) {
    state.absError = err.status===409
      ? 'Подтверждение отклонено: сохранённый период изменён в другом окне. Доступность этим действием не изменена. Откройте свежий черновик.'
      : `Подтверждение отклонено: ${err.message}`;
  } finally {
    state.absPending = false;
    updateAbsenceFeedback();
  }
}
async function returnFromAbsence(period,returnedOn) {
  if (!returnedOn || returnedOn<period.starts_on || returnedOn>period.ends_on) {
    message('Укажите день досрочного возврата внутри периода отсутствия.');
    return;
  }
  if (!await confirmAction('Подтвердить досрочный возврат?', [
    `Человек: ${graphName(state.absActiveGraph,'people',period.person_id)}.`,
    `Первый день доступности: ${returnedOn}. Это сразу изменит последующие расчёты.`
  ], 'Подтвердить возврат')) return;
  try {
    await send(`/admin/absences/${encodeURIComponent(period.id)}/cancel`, 'POST', {returned_on:returnedOn});
    await refreshAbsences();
    message('Досрочный возврат подтверждён; ревизия доступности изменилась.');
  } catch (err) {message(`Возврат не подтверждён: ${err.message}`);}
}
async function refreshAbsences() {
  if (state.absRefreshing) return;
  state.absRefreshing = true;
  try {
    const [confirmed,drafts,active] = await Promise.all([api('/admin/absences'),api('/admin/absence-drafts'),api('/admin/active/graph')]);
    state.absConfirmed = confirmed;
    state.absDrafts = drafts.drafts;
    state.absActiveGraph = active.active?.graph||null;
    render();
  } finally {state.absRefreshing=false;}
}
function renderAbsences(root) {
  root.innerHTML = heading('Отсутствия','Сохранённый черновик не влияет на маршруты. Подтверждение и досрочный возврат меняют доступность для следующих расчётов без публикации каталога.');
  if (!state.absConfirmed) {
    root.append(el('div','Загрузка периодов…','empty'),button('Обновить периоды',()=>refreshAbsences().catch(err=>message(err.message,'error'))));
    refreshAbsences().catch(err=>message(err.message,'error'));
    return;
  }
  const confirmed = el('div',`<h2>Подтверждённые периоды <span class="badge">ревизия доступности ${state.absConfirmed.availability_revision}</span></h2>`,'card');
  if (!state.absConfirmed.periods.length) confirmed.append(el('div','Подтверждённых периодов пока нет.','empty'));
  for (const period of state.absConfirmed.periods) {
    const card = el('div','','subcard');
    card.append(el('strong',esc(graphName(state.absActiveGraph,'people',period.person_id))));
    card.append(el('p',`Отсутствие с ${esc(period.starts_on)} по ${esc(period.ends_on)} включительно. Первый день доступности: <strong>${esc(period.returned_on||nextDay(period.ends_on))}</strong>${period.returned_on?' · досрочный возврат':''}.`));
    if (!period.returned_on) {
      const input = field(card,'Первый день досрочной доступности',period.starts_on,()=>{},{type:'date',draft:false});
      card.append(button('Досрочно вернуть',()=>returnFromAbsence(period,input.value),'danger'));
    }
    confirmed.append(card);
  }
  root.append(confirmed);
  const drafts = el('div','<h2>Черновики отсутствий</h2>','card');
  if (!state.absDrafts.length) drafts.append(el('div','Черновиков пока нет.','empty'));
  for (const draft of state.absDrafts) {
    const row = el('div',`${esc(graphName(state.absActiveGraph,'people',draft.person_id))} · ${esc(draft.starts_on)} — ${esc(draft.ends_on)} · ревизия ${draft.revision}`,'subcard');
    row.append(button('Открыть',()=>switchAbsence(draft)));
    drafts.append(row);
  }
  root.append(drafts);
  const editor = el('div','<h2>Новый или сохранённый черновик</h2>','card');
  editor.id = 'absence-editor';
  if (!state.absActiveGraph) {
    editor.append(el('div','Сначала опубликуйте каталог с людьми, затем создайте черновик отсутствия.','empty'));
    root.append(editor);
    return;
  }
  if (!state.absEditing) beginAbsence();
  const draft = state.absEditing;
  editor.append(el('p',draft.id?`Черновик ${esc(draft.id)} · ревизия ${draft.revision}`:'Новый черновик'));
  const badge = el('span');badge.id='absence-state';editor.append(badge);
  select(editor,'Человек',draft.person_id,state.absActiveGraph.people||[],value=>changeAbsence('person_id',value),{draft:false});
  field(editor,'Первый день отсутствия',draft.starts_on,value=>changeAbsence('starts_on',value),{type:'date',draft:false});
  field(editor,'Последний день отсутствия',draft.ends_on,value=>changeAbsence('ends_on',value),{type:'date',draft:false});
  const returnDate = el('p','','hint');returnDate.id='absence-return-date';editor.append(returnDate);
  const hint = el('p','','hint');hint.id='absence-confirm-hint';hint.setAttribute('role','status');editor.append(hint);
  const error = el('p','','field-error');error.id='absence-error';error.setAttribute('role','alert');editor.append(error);
  const actions = el('div','','row');
  const save = button('Сохранить черновик',saveAbsence,'action');save.id='save-absence';actions.append(save);
  if (draft.id) {const confirm=button('Отдельно подтвердить',confirmAbsence);confirm.id='confirm-absence';actions.append(confirm);}
  const newPeriod = button('Новый период',()=>switchAbsence());newPeriod.id='new-absence';actions.append(newPeriod);
  editor.append(actions);
  root.append(editor);
  updateAbsenceFeedback();
}

function nextDay(date){if(!date)return '—';const d=new Date(`${date}T00:00:00Z`);if(Number.isNaN(d.valueOf()))return '—';d.setUTCDate(d.getUTCDate()+1);return d.toISOString().slice(0,10)}

async function restoreRoute(route,{startup=false}={}) {
  const run=++routeRun;
  if(!route)return;
  if(route.draft&&route.draft!==state.draft?.id&&!guardLeave()){syncRoute();return;}
  restoringRoute=true;state.diagnosticOrigin=null;clearMessage();setBusy(true);
  try {
    const [draft,version]=await Promise.all([
      route.draft&&route.draft!==state.draft?.id?api(`/admin/drafts/${encodeURIComponent(route.draft)}`):null,
      route.version?api(`/admin/versions/${encodeURIComponent(route.version)}`):null
    ]);
    if(run!==routeRun)return;
    if(draft){state.draft=draft;state.graph=clone(draft.graph);state.dirty=false;state.cabinetEditingPR=JSON.parse(sessionStorage.getItem('editingPR:'+draft.id)||'null');resetDraftContext();}
    state.viewGraph=version?.graph||null;state.viewVersionID=version?.version_id||null;
    state.ruleContext={resource:route.contextResource||'',category:route.contextCategory||''};
    state.cabinetPRID=route.pr||'';state.page=route.page;state.lastPage[sectionFor(route.page)]=route.page;
    if(route.entity)state.selected[route.page]=route.entity;
    if(route.page==='review'){
 state.impact.reportID=route.impact||(startup?localStorage.getItem('impactID'):'')||'';
      const preview=route.preview||(startup?localStorage.getItem('previewID'):'');
      const prepared=route.prepared||(startup?localStorage.getItem('preparedVersionId'):'');
      if(preview)await loadPreview(preview);else if(prepared)await loadPrepared(prepared);
 state.impact.reportID=route.impact||(startup?localStorage.getItem('impactID'):'')||state.impact.reportID||'';
    }
    if(run!==routeRun)return;
    render();
  }catch(error){if(run===routeRun){state.page='home';render();message(`Не удалось открыть адрес: ${error.message}. Сохранённые данные не изменены.`);}}
  finally{if(run===routeRun){restoringRoute=false;setBusy(false);syncRoute();}}
}
window.addEventListener('popstate',()=>restoreRoute(parseWorkspaceURL(location.hash)));
window.addEventListener('hashchange',()=>{if(!restoringRoute&&location.hash!==workspaceURL(currentRoute()))restoreRoute(parseWorkspaceURL(location.hash));});
async function boot(){
 try{state.session=await api('/admin/session');if(state.session.user)state.authority=await api('/admin/responsibility').catch(()=>null);state.sessionReady=true;const initialRoute=parseWorkspaceURL(location.hash);if(state.session.enabled&&!state.session.user){restoringRoute=false;render();return}if(initialRoute)await restoreRoute(initialRoute,{startup:true});else{restoringRoute=false;render();if(!state.session.enabled){const preview=localStorage.getItem('previewID'),prepared=localStorage.getItem('preparedVersionId');if(preview||prepared)await restoreRoute({page:'review',preview:preview||'',prepared:prepared||''},{startup:true})}}}
 catch(e){state.sessionReady=true;state.session={enabled:true,configured:false};render();message('Кабинет недоступен: '+e.message,'error')}
}
boot();

function renderAccount(){
 let box=document.getElementById('cabinet-account');if(!box){box=el('div','','row');box.id='cabinet-account';document.querySelector('header').append(box)}box.replaceChildren();
 if(!state.session?.enabled)return;const user=state.session.user;box.append(el('span',esc(user.name)+' · '+(user.role==='admin'?'Администратор':'Редактор')));box.append(button('Выйти',async()=>{if(!guardLeave())return;try{await send('/admin/session/logout','POST',{});clearCabinetContext();state.session.user=null;state.session.csrf_token=null;render()}catch(e){message(e.message,'error')}}));
}
function clearCabinetContext(){state.authority=null;accountEpoch++;routeRun++;api.clear();state.draft=null;state.graph=null;state.dirty=false;state.cabinetEditingPR=null;state.cabinetPRID='';state.page='home';state.active=null;resetDraftContext();for(const key of ['previewID','preparedVersionId','impactID'])localStorage.removeItem(key);state.impact={};state.absEditing=null;state.absBaseline=null;state.absSaved=null;state.absConfirmed=null;state.notice='';}
function renderLogin(){
 $('#navigation').replaceChildren();document.getElementById('cabinet-account')?.remove();$('#status').textContent='Кабинет настройки';const root=$('#content');root.innerHTML=heading('Вход в кабинет','Редакторы готовят предложения. Администратор рассматривает и публикует каждый PR отдельно.');
 if(!state.session.configured){root.append(el('p','Учётные записи ещё не настроены. Администратору сервера нужно задать ADMIN_ACCOUNTS_FILE и перезапустить сервер.','order-warning'));return}
 const form=document.createElement('form');form.className='card login-form';const login=document.createElement('input');login.autocomplete='username';login.required=true;login.setAttribute('aria-label','Логин');const password=document.createElement('input');password.type='password';password.autocomplete='current-password';password.required=true;password.setAttribute('aria-label','Пароль');
 for(const [label,control] of [['Логин',login],['Пароль',password]]){const wrap=el('label',label,'field');wrap.append(control);form.append(wrap)}const submit=button('Войти',null,'action');submit.type='submit';form.append(submit);root.append(form);
 form.onsubmit=async event=>{event.preventDefault();if(submit.disabled)return;submit.disabled=true;try{const session=await send('/admin/session/login','POST',{id:login.value,password:password.value});clearCabinetContext();state.session=session;state.authority=await api('/admin/responsibility').catch(()=>null);const route=parseWorkspaceURL(location.hash);if(route)await restoreRoute(route);else{restoringRoute=false;render();syncRoute()}}catch(e){message(e.message,'error');password.value='';password.focus()}finally{submit.disabled=false}};
}
function selectPR(prID){state.cabinetPRID=prID;nav('cabinet')}
function renderProposalWorkflow(root){
 const bar=el('section','','card operator-workflow');bar.dataset.operatorWorkflow='true';bar.setAttribute('aria-label','Путь предложения');bar.append(el('p','Сохранить черновик → отправить отдельный PR → рассмотрение → принятие и публикация. Черновик не меняет действующие маршруты.','hint'));
 if(state.dirty)bar.append(button('Сохранить черновик',saveDraft,'action'));
 else if(state.cabinetEditingPR){bar.append(el('p',`Исправление PR: ${esc(state.cabinetEditingPR.title)} · исходная редакция ${state.cabinetEditingPR.revision}`));bar.append(button('Сохранить исправление в PR',applyProposalEdit,'action'),button('Вернуться к PR',()=>selectPR(state.cabinetEditingPR.id)));}
 else if(state.draft.owner_id!==state.session.user.id){bar.append(el('p','Этот черновик принадлежит другому автору или создан до кабинета. Создайте личную копию перед отправкой.'));bar.append(button('Создать личную копию черновика',copyPersonalDraft,'action'));}
 else bar.append(button('Отправить черновик на рассмотрение',submitProposal,'action'));
 bar.append(button('Открыть очередь PR',()=>selectPR('')));root.prepend(bar);
}
async function submitProposal(){
 if(!state.draft||state.dirty){message('Сначала сохраните личный черновик.');return}
 const source={id:state.draft.id,revision:state.draft.revision};const dialog=el('dialog','','confirmation');dialog.setAttribute('aria-label','Отправить предложение');dialog.append(el('h2','Отправить отдельный PR'),el('p',`Отправляется сохранённая ревизия ${source.revision}. Последующие изменения черновика не изменят этот PR.`));
 const title=document.createElement('input');title.maxLength=200;title.setAttribute('aria-label','Название PR');const description=document.createElement('textarea');description.maxLength=16000;description.setAttribute('aria-label','Зачем нужны изменения');for(const [label,control] of [['Название PR',title],['Зачем нужны изменения',description]]){const wrap=el('label',label,'field');wrap.append(control);dialog.append(wrap)}
 const actions=el('div','','row');const cancel=button('Отмена',()=>dialog.close());const submit=button('Отправить PR',async()=>{if(submit.disabled)return;if(!title.value.trim()){title.focus();return}submit.disabled=true;try{const p=await send('/admin/pull-requests','POST',{draft_id:source.id,expected_revision:source.revision,title:title.value,description:description.value});dialog.close();selectPR(p.id);message('Предложение отправлено. Действующая конфигурация не изменилась.')}catch(e){message(e.message,'error');submit.disabled=false}},'action');actions.append(cancel,submit);dialog.append(actions);dialog.addEventListener('close',()=>dialog.remove(),{once:true});document.body.append(dialog);dialog.showModal();title.focus();
}
async function editProposal(p){
 if(!guardLeave())return;const d=await send('/admin/drafts','POST',{id:id('pr-edit'),graph:p.graph,base_version_id:p.base_version_id});state.draft=d;state.graph=clone(d.graph);state.dirty=false;resetDraftContext();state.cabinetEditingPR={id:p.id,revision:p.revision,title:p.title,description:p.description};sessionStorage.setItem('editingPR:'+d.id,JSON.stringify(state.cabinetEditingPR));state.page='policies';syncRoute(true);render();message('Открыта личная копия предложения. Сохраните граф, затем явно сохраните исправление в PR.');
}
async function applyProposalEdit(){
 const p=state.cabinetEditingPR;if(!p||state.dirty||!state.draft)return;const draftID=state.draft.id,epoch=draftEpoch,revision=state.draft.revision;
 if(!await confirmAction('Сохранить исправление в PR',[p.title,'Прежний кандидат и обязательная проверка будут сняты. Действующая версия не меняется.'],'Сохранить исправление'))return;
 try{const d=await api('/admin/drafts/'+encodeURIComponent(draftID));if(d.revision!==revision)throw new Error('Черновик изменился; перечитайте сохранённую ревизию');if(epoch!==draftEpoch||state.dirty)throw new Error('Локальные поля изменились; сохраните их перед отправкой');await send('/admin/pull-requests/'+encodeURIComponent(p.id),'PUT',{expected_revision:p.revision,title:p.title,description:p.description,graph:d.graph});sessionStorage.removeItem('editingPR:'+draftID);state.cabinetEditingPR=null;selectPR(p.id);message('Предложение исправлено. Подготовьте и проверьте новую редакцию.')}catch(e){message('Исправление не сохранено: '+e.message+'. Ваш черновик остаётся доступен.','error')}
}

async function copyPersonalDraft(){if(state.dirty){message('Сначала сохраните или отмените изменения.');return}try{const active=await api('/admin/active');if(active.active&&!await confirmAction('Личная копия исторического черновика',['Основанием станет текущая опубликованная версия. Все отличия полного графа будут видны как изменения PR.'],'Создать личную копию'))return;const d=await send('/admin/drafts','POST',{id:id('draft-copy'),base_version_id:active.active?.version_id||'',graph:state.draft.graph});await loadDraft(d.id);message('Создана личная копия. Перед отправкой проверьте все отличия от действующей версии.')}catch(e){message(e.message,'error')}}
