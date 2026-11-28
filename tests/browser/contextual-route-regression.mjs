import assert from 'node:assert/strict';
import fs from 'node:fs';
const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Use an isolated Compose project');
const base=process.env.UI_BASE_URL||'http://router:8081',out='/evidence';
const browser=await chromium.launch({headless:true}),contexts=[],errors=[],requests=[];
let admin,editor;
const graph=JSON.parse(fs.readFileSync('/src/examples/enterprise/catalog-testing.json'));
const make=async(login)=>{
 const context=await browser.newContext({viewport:{width:1366,height:1000},acceptDownloads:true});contexts.push(context);
 const p=await context.newPage();p.on('pageerror',e=>errors.push(e.message));p.on('dialog',d=>d.accept());
 p.on('request',r=>{if(r.url().includes('/admin/policy-context')||r.url().includes('/admin/prepare'))requests.push({url:r.url(),body:r.postData()});});
 await p.goto(base);await p.getByRole('textbox',{name:'Логин',exact:true}).fill(login);await p.getByRole('textbox',{name:'Пароль',exact:true}).fill('context-test-password');await p.getByRole('button',{name:'Войти',exact:true}).click();await p.getByRole('heading',{name:'Конфигурации',exact:true}).waitFor();return p;
};
const click=(p,label)=>p.getByRole('button',{name:label,exact:true}).click();
const go=async(p,path)=>{await p.evaluate(hash=>location.hash=hash,'#/'+path);await p.waitForLoadState('networkidle');};
const notice=(p,text)=>p.locator('#notice').filter({hasText:text}).waitFor();
const api=async(p,path,method='GET',data,want=200)=>{
 const session=await(await p.request.get(base+'/admin/session')).json();const response=await p.request.fetch(base+path,{method,data,headers:{'X-CSRF-Token':session.csrf_token||''}});
 const result=await response.json();assert.equal(response.status(),want,`${path}: ${JSON.stringify(result)}`);return result;
};
const pr=async(p,title)=>{await click(p,'Отправить черновик на рассмотрение');const d=p.getByRole('dialog',{name:'Отправить предложение'});await d.getByRole('textbox',{name:'Название PR'}).fill(title);await d.getByRole('textbox',{name:'Зачем нужны изменения'}).fill('Независимая изолированная проверка контекстного редактора и смешанных этапов.');await d.getByRole('button',{name:'Отправить PR',exact:true}).click();await p.getByRole('heading',{name:title,exact:true}).waitFor();return new URLSearchParams((await p.evaluate(()=>location.hash)).split('?')[1]).get('pr');};
const preparePR=async(id)=>{await go(admin,'cabinet?pr='+id);await click(admin,'Подготовить и проверить PR');await admin.getByRole('heading',{name:'Результаты обязательных проверок',exact:true}).waitFor();const details=await api(admin,'/admin/pull-requests/'+id);assert.equal(details.preview.passed,true);assert.equal(details.preview.cases.length,28);return details;};
const accept=async()=>{const ack=admin.getByRole('checkbox',{name:'Подтверждаю рассмотрение общих требований и их охвата'});if(await ack.count())await ack.check();await click(admin,'Принять и опубликовать');await admin.getByRole('dialog').getByRole('button',{name:'Принять и опубликовать',exact:true}).click();await notice(admin,'PR принят и опубликован');};
const researchReady=async(p)=>{await p.locator('.route-research-status').filter({hasText:/Исследовано/}).waitFor();};
const sequence=(p)=>p.locator('.contextual-sequence');
const exact=async(p,days,purpose='migration')=>{await p.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).fill(String(days));await p.getByRole('textbox',{name:'Код цели (если указан)',exact:true}).fill(purpose);await click(p,'Рассчитать');await notice(p,'Произвольная проверка рассчитана');};
const calculate=async(p,version,resource='demo-redis-empty',days=31,purpose='migration',virtual=[])=>api(p,'/admin/versions/'+version+'/calculate','POST',{requester_id:'requester',resource_id:resource,access_type_id:'db_read',duration_days:days,purpose,virtual_absent_user_ids:virtual});

try{
 admin=await make('admin');editor=await make('editor');
 const initialID='context-initial-'+Date.now(),starting=await api(admin,'/admin/active/graph');graph.resources[0].name='Contextual initial '+initialID;
 await api(admin,'/admin/drafts','POST',{id:initialID,base_version_id:starting.active?.version_id||'',graph},201);
 await go(admin,'rules/layouts/demo-layout-demo-redis-empty?draft='+initialID);await researchReady(admin);
 let text=await sequence(admin).innerText();assert.match(text,/Чтение БД/);assert.match(text,/Общий контроль ИБ: БД дольше 30 дней/);assert.doesNotMatch(text,/PostgreSQL|Склад|Финансов|Транспорт/);
 assert.equal(await sequence(admin).locator('.scheme-stage').count(),3,'empty unrelated common uses stage must disappear');
 await admin.screenshot({path:out+'/redis-context.jpg',fullPage:true});
 const initialPR=await pr(admin,'Начальная учебная версия');await preparePR(initialPR);await accept();
 let active=await api(admin,'/admin/active/graph');const originalVersion=active.active.version_id;
 // A real editor creates a private task with its own purpose and scope.
 await go(editor,'home');await click(editor,'Создать из активной версии');await editor.getByRole('heading',{name:'Категории',exact:true,level:1}).waitFor();
 const draftID=new URLSearchParams((await editor.evaluate(()=>location.hash)).split('?')[1]).get('draft');
 await go(editor,'rules/policies?draft='+draftID);await click(editor,'Добавить');await editor.getByRole('textbox',{name:'Название',exact:true}).fill('Обычная проверка Redis migration');
 await click(editor,'Добавить условие');await editor.getByRole('combobox',{name:'Условие 1',exact:true}).selectOption('resource_eq');await editor.getByRole('combobox',{name:'Ресурс',exact:true}).selectOption('demo-redis-empty');
 await click(editor,'Добавить условие');await editor.getByRole('combobox',{name:'Условие 2',exact:true}).selectOption('purpose_eq');await editor.getByRole('textbox',{name:'Код цели',exact:true}).fill('migration');
 await click(editor,'Добавить задачу');await editor.getByRole('combobox',{name:'Роль согласующих',exact:true}).selectOption('security_reviewer');await editor.getByRole('combobox',{name:'Сколько согласий',exact:true}).selectOption('all');await editor.getByRole('combobox',{name:'Этап общей схемы',exact:true}).selectOption('common-controls');
 await click(editor,'Сохранить весь граф');await notice(editor,'Сохранено:');let draft=await api(editor,'/admin/drafts/'+draftID);const ordinary=draft.graph.policies.find(p=>p.name==='Обычная проверка Redis migration');assert.equal(draft.graph.policy_semantics_version,5);assert.equal(ordinary.protected,undefined);assert.equal(ordinary.tasks[0].position,'common-controls');
 await researchReady(editor);assert.match(await sequence(editor).innerText(),/Обычная политика/);assert.doesNotMatch(await sequence(editor).innerText(),/PostgreSQL|Склад/);
 const mixedPR=await pr(editor,'Смешанный этап Redis');const mixed=await preparePR(mixedPR);assert.ok(mixed.common_warnings.some(w=>w.code==='mixed_parallel_task_changed'));await accept();
 active=await api(admin,'/admin/active/graph');const mixedVersion=active.active.version_id;
 const short=await calculate(admin,mixedVersion,undefined,30),long=await calculate(admin,mixedVersion,undefined,31);
 assert.equal(short.result.Ready.length,2);assert.deepEqual(short.result.Ready[1].Tasks.map(t=>t.PolicyTaskID),[ordinary.tasks[0].id]);
 assert.equal(long.result.Ready.length,3);const parallel=long.result.Ready[1].Tasks;
 assert.deepEqual(new Set(parallel.map(t=>t.PolicyTaskID)),new Set(['demo-db-long-security-task',ordinary.tasks[0].id]));assert.ok(parallel.every(t=>t.CandidateUserIDs.includes('security-mina')));assert.equal(long.result.Ready[2].Tasks[0].PolicyTaskID,'db-duration-review');
 const neighbor=await calculate(admin,mixedVersion,'demo-pg-local');assert.ok(neighbor.result.Ready.flatMap(s=>s.Tasks).every(t=>t.PolicyTaskID!==ordinary.tasks[0].id));
 const old=await calculate(admin,originalVersion);assert.equal(old.result.Ready[1].Tasks.length,1,'old semantic 4 version is immutable');
 fs.writeFileSync(out+'/mixed-calculations.json',JSON.stringify({short,long,neighbor,old},null,2));
 // New draft includes all accepted work, exact mode prepares it explicitly.
 await go(editor,'home');await click(editor,'Создать из активной версии');await editor.getByRole('heading',{name:'Категории',exact:true,level:1}).waitFor();
 const inspectDraft=new URLSearchParams((await editor.evaluate(()=>location.hash)).split('?')[1]).get('draft');
 await go(editor,'rules/layouts/demo-layout-demo-redis-empty?draft='+inspectDraft);await researchReady(editor);await click(editor,'Маршрут конкретной заявки');
 await editor.getByRole('combobox',{name:'Вид доступа',exact:true}).selectOption('db_read');
 await editor.getByRole('textbox',{name:'Код цели (если указан)',exact:true}).fill('migration');await editor.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).fill('31');
 assert.equal(await editor.getByRole('button',{name:'Рассчитать',exact:true}).isDisabled(),true);
 await click(editor,'Сохранить весь черновик и подготовить для расчёта');await notice(editor,'Подготовлена версия');await exact(editor,31);
 const exactBox=editor.locator('#test-feedback');assert.match(await exactBox.innerText(),/demo-redis-empty.*локальная схема/);assert.equal(await exactBox.locator('.route-stage').count(),3);assert.equal(await exactBox.locator('.route-stage').nth(1).locator('.task').count(),2);
 assert.equal(await exactBox.locator('.route-stage').nth(1).locator('.task.protected-common').count(),1);assert.match(await exactBox.innerText(),/Обычная политика/);
 await editor.screenshot({path:out+'/redis-exact-parallel.jpg',fullPage:true});
 await editor.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).fill('30');assert.match(await exactBox.innerText(),/Предыдущий результат/);await exact(editor,30);assert.equal(await exactBox.locator('.route-stage').count(),2);
 // Late calculate answers cannot claim fresh results after input changes.
 let release,seen;const intercepted=new Promise(r=>seen=r);await editor.route('**/calculate',async route=>{seen();await new Promise(r=>release=r);await route.continue();});
 await editor.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).fill('31');await click(editor,'Рассчитать');await Promise.race([intercepted,new Promise((_,reject)=>setTimeout(()=>reject(new Error('Calculate request was not intercepted')),10000))]);
 await editor.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).fill('30');release();await editor.waitForFunction(()=>document.querySelector('#calculate-test').textContent==='Рассчитать');await editor.unroute('**/calculate');assert.match(await exactBox.innerText(),/Предыдущий результат/);
 // Unsaved layout predicates immediately stale the exact source; background research must keep focus.
 await click(editor,'Возможная последовательность');await click(editor,'Добавить условие');await editor.getByRole('combobox',{name:'Условие 2',exact:true}).selectOption('duration_lte');const duration=editor.getByRole('spinbutton',{name:'Не больше дней',exact:true});
 const beforeRequests=requests.filter(r=>r.url.includes('/admin/policy-context')&&JSON.parse(r.body||'{}').layout_id).length;
 await duration.fill('30');await duration.focus();await researchReady(editor);assert.equal(await duration.evaluate(n=>n===document.activeElement),true);assert.equal(await duration.inputValue(),'30');
 assert.doesNotMatch(await sequence(editor).innerText(),/Общий контроль ИБ: БД дольше 30 дней|Бизнес-владелец: длительный доступ/);assert.match(await sequence(editor).innerText(),/Обычная проверка Redis migration/);
 const afterRequests=requests.filter(r=>r.url.includes('/admin/policy-context')&&JSON.parse(r.body||'{}').layout_id).length;assert.ok(afterRequests-beforeRequests<=2,'typing must debounce research');
 await click(editor,'Маршрут конкретной заявки');assert.equal(await editor.getByRole('button',{name:'Рассчитать',exact:true}).isDisabled(),true);assert.equal(await editor.getByRole('textbox',{name:'Срок, дней (пусто — не указан)',exact:true}).inputValue(),'30');
 // Protection persists through direct JSON, new draft and PR/rebase.
 draft=await api(editor,'/admin/drafts/'+inspectDraft);let bypass=structuredClone(draft.graph);bypass.policies.find(p=>p.protected).protected=false;
 await api(editor,'/admin/drafts/'+inspectDraft,'PUT',{expected_revision:draft.revision,graph:bypass},403);
 await api(editor,'/admin/drafts','POST',{id:'forbidden-branch',base_version_id:mixedVersion,graph:bypass},403);
 bypass=structuredClone(draft.graph);bypass.common_stages.reverse();await api(editor,'/admin/drafts/'+inspectDraft,'PUT',{expected_revision:draft.revision,graph:bypass},403);
 // 390 px and keyboard in actual form, keeping the in-progress graph.
 await editor.setViewportSize({width:390,height:844});await click(editor,'Возможная последовательность');await researchReady(editor);assert.equal(await editor.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth+1),true);await editor.getByRole('button',{name:'Обновить последовательность',exact:true}).focus();await editor.keyboard.press('Enter');await researchReady(editor);await editor.screenshot({path:out+'/mobile-context.jpg',fullPage:true});
 assert.deepEqual(errors,[]);fs.writeFileSync(out+'/browser-results.json',JSON.stringify({passed:true,mandatory_cases:28,page_errors:errors,checks:['joint Redis context','real ordinary mixed placement','admin/editor PR publication','30/31 exact route','same person independent tasks','neighbor scope','immutable v4','explicit preparation','late calculation','unsaved graph stale','focus and debounce','JSON/new-branch protection','390px keyboard'],requests:requests.map(r=>({url:r.url,layout_id:JSON.parse(r.body||'{}').layout_id||'',policy_id:JSON.parse(r.body||'{}').policy_id||''}))},null,2));
 console.log('PASS contextual editor, 28 mandatory cases, real editor/admin forms and mixed publication, precise 30/31 routes, stale/late answers, protected boundaries, focus/390px; JS errors 0');
}catch(error){await admin?.screenshot({path:out+'/failure-admin.jpg',fullPage:true}).catch(()=>{});await editor?.screenshot({path:out+'/failure-editor.jpg',fullPage:true}).catch(()=>{});console.error('page errors',errors);throw error;}finally{for(const c of contexts)await c.close();await browser.close();}
