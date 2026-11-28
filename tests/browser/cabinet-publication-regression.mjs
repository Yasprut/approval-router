import assert from 'node:assert/strict';
import fs from 'node:fs';
import {setTimeout as delay} from 'node:timers/promises';
import {chromium} from 'playwright';
if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Use an isolated Compose project');
const base=process.env.UI_BASE_URL||'http://router:8081',out='/evidence',browser=await chromium.launch({headless:true});
const contexts=[],errors=[];
const make=async(id)=>{const context=await browser.newContext({viewport:{width:1366,height:900},acceptDownloads:true});contexts.push(context);const page=await context.newPage();page.on('pageerror',e=>errors.push(e.message));page.on('dialog',d=>d.accept());await page.goto(base);await page.getByRole('textbox',{name:'Логин',exact:true}).fill(id);await page.getByRole('textbox',{name:'Пароль',exact:true}).fill('test-password');await page.getByRole('button',{name:'Войти',exact:true}).click();await page.getByRole('heading',{name:'Конфигурации',exact:true}).waitFor();return page};
const click=(page,label)=>page.getByRole('button',{name:label,exact:true}).click();
const api=async(page,path,method='GET',data,want=200)=>{const session=await(await page.request.get(base+'/admin/session')).json();const response=await page.request.fetch(base+path,{method,data,headers:session.csrf_token?{'X-CSRF-Token':session.csrf_token}:{}});const result=await response.json();assert.equal(response.status(),want,`${path}: ${JSON.stringify(result)}`);return result};
const go=async(page,path)=>{await page.evaluate(hash=>location.hash=hash,'#/'+path);await page.waitForLoadState('networkidle')};
const notice=(page,text)=>page.locator('#notice').filter({hasText:text}).waitFor();
const saveDraft=async(page,draftID)=>{
 const path='/admin/drafts/'+encodeURIComponent(draftID);
 for(let attempt=1;attempt<=3;attempt++){
  const [response]=await Promise.all([
   page.waitForResponse(r=>r.request().method()==='PUT'&&new URL(r.url()).pathname===path),
   click(page,'Сохранить весь граф'),
  ]);
  if(response.status()===429&&attempt<3){
   await delay(Number(response.headers()['retry-after']||3)*1000);
   continue;
  }
  assert.equal(response.status(),200,await response.text());
  await notice(page,/^Сохранено: ревизия /);
  return;
 }
};
const openPR=async(page,id)=>{await go(page,'cabinet?pr='+id);await page.getByRole('heading',{name:'Изменения этого предложения',exact:true}).waitFor()};
const submit=async(page,title)=>{await click(page,'Отправить черновик на рассмотрение');const dialog=page.getByRole('dialog',{name:'Отправить предложение'});await dialog.getByRole('textbox',{name:'Название PR'}).fill(title);await dialog.getByRole('textbox',{name:'Зачем нужны изменения'}).fill('Проверяем самостоятельное предложение без перезаписи другого PR.');await dialog.getByRole('button',{name:'Отправить PR',exact:true}).click();await page.getByRole('heading',{name:title,exact:true}).waitFor();return new URLSearchParams((await page.evaluate(()=>location.hash)).split('?')[1]).get('pr')};
const prepare=async(page)=>{
 await click(page,'Подготовить и проверить PR');
 await page.getByRole('heading',{name:'Итог обязательных проверок PR',exact:true}).waitFor();
 const results=page.locator('.preview-results');
 assert.match(await results.innerText(),/Обязательные проверки всей системы: 22\/22 — пройдены/);
};
const accept=async(page)=>{await click(page,'Принять и опубликовать');const dialog=page.getByRole('dialog');await dialog.getByRole('button',{name:'Принять и опубликовать',exact:true}).click();await page.locator('#content').getByText('Принят и опубликован',{exact:false}).first().waitFor();await notice(page,'PR принят и опубликован')};
let admin,e1,e2;
try{
 admin=await make('admin');e1=await make('editor1');e2=await make('editor2');
 await click(admin,'Создать пустой черновик');
 const categoryList=admin.getByRole('complementary',{name:'Категории',exact:true});
 const resourceList=admin.getByRole('complementary',{name:'Ресурсы',exact:true});
 const emptyList='Записей пока нет. Добавьте первую.';
 await categoryList.getByText(emptyList,{exact:true}).waitFor();
 const emptyDraftID=new URLSearchParams(new URL(admin.url()).hash.split('?')[1]).get('draft');
 await click(admin,'Ресурсы');
 await resourceList.getByText(emptyList,{exact:true}).waitFor();
 await click(admin,'Справочники');
 await categoryList.getByRole('button',{name:'Добавить',exact:true}).click();
 await admin.locator('[data-entity-form=categories]').getByRole('textbox',{name:'Название',exact:true}).fill('Структурный узел');
 await click(admin,'Ресурсы');
 await resourceList.getByRole('button',{name:'Добавить',exact:true}).click();
 const rootForm=admin.locator('[data-entity-form=resources]');
 await rootForm.getByRole('textbox',{name:'Название',exact:true}).fill('Учебная компания');
 await rootForm.locator('select[data-field=category_id]').selectOption({label:'Структурный узел'});
 await saveDraft(admin,emptyDraftID);
 const savedRoot=await api(admin,'/admin/drafts/'+emptyDraftID);
 assert.equal(savedRoot.revision,2);
 assert.equal(savedRoot.graph.categories.length,1);
 assert.equal(savedRoot.graph.resources.length,1);
 assert.equal(savedRoot.graph.resources[0].name,'Учебная компания');
 assert.equal(savedRoot.graph.resources[0].category_id,savedRoot.graph.categories[0].id);
 assert.ok(!savedRoot.graph.resources[0].parent_id);
 assert.equal(savedRoot.graph.resources[0].requestable,false);
 await admin.reload();
 await resourceList.getByRole('button',{name:/Учебная компания/}).waitFor();
 assert.deepEqual(errors,[]);
 console.log('PASS empty draft renders both lists, saves the first category and root resource, and restores them after reload');

 const graph=JSON.parse(fs.readFileSync('/fixtures/catalog.json'));
 const anonymous=await browser.newContext();contexts.push(anonymous);assert.equal((await anonymous.request.post(base+'/admin/drafts',{data:{}})).status(),401);
 // Bootstrap only this isolated database through the same PR gates.
 await api(admin,'/admin/drafts','POST',{id:'initial',base_version_id:'',graph},201);
 const initial=await api(admin,'/admin/pull-requests','POST',{draft_id:'initial',expected_revision:1,title:'Исходная версия',description:'Учебная конфигурация'},201);
 await openPR(admin,initial.id);await prepare(admin);await accept(admin);
 const active=await api(admin,'/admin/active/graph');const root=graph.resources[0];
 // Create both branches before either change is published, using actual UI.
 for(const page of [e1,e2]){await go(page,'home');await click(page,'Создать из активной версии');await page.getByRole('heading',{name:'Категории',exact:true,level:1}).waitFor()}
 const d1=new URLSearchParams((await e1.evaluate(()=>location.hash)).split('?')[1]).get('draft');const d2=new URLSearchParams((await e2.evaluate(()=>location.hash)).split('?')[1]).get('draft');
 await api(e2,'/admin/drafts/'+d1,'GET',undefined,403);await api(e2,'/admin/drafts/'+d1,'PUT',{expected_revision:1,graph},403);await api(e1,'/admin/publish','POST',{},403);
 const people=graph.people[0];
 await go(e1,'catalog/people/'+encodeURIComponent(people.id)+'?draft='+d1);await e1.getByRole('textbox',{name:'Название',exact:true}).fill('Первый редактор сохранил имя');await saveDraft(e1,d1);const pr1=await submit(e1,'Отдельный PR первого редактора');
 await go(e2,'catalog/resources/'+encodeURIComponent(root.id)+'?draft='+d2);await e2.getByRole('textbox',{name:'Название',exact:true}).fill('Второй редактор сохранил ресурс');await saveDraft(e2,d2);const pr2=await submit(e2,'Отдельный PR второго редактора');
 await api(e1,'/admin/pull-requests/'+pr1+'/accept','POST',{},403);
 await openPR(admin,pr2);await prepare(admin);const stale=await api(admin,'/admin/pull-requests/'+pr2);
 await openPR(admin,pr1);await prepare(admin);await admin.screenshot({path:out+'/pr-before-publication.jpg'});await accept(admin);
 await api(admin,'/admin/pull-requests/'+pr2+'/accept','POST',{expected_revision:stale.pull_request.revision,review_id:stale.preview.id,approved_result_sha256:stale.preview.result_sha256},409);
 await openPR(admin,pr2);await admin.getByRole('heading',{name:'Действующая версия изменилась',exact:true}).waitFor();await click(admin,'Обновить основание PR');await notice(admin,'Основание обновлено');await prepare(admin);await accept(admin);
 let final=await api(admin,'/admin/active/graph');assert.equal(final.active.graph.people.find(p=>p.id===people.id).name,'Первый редактор сохранил имя');assert.equal(final.active.graph.resources.find(r=>r.id===root.id).name,'Второй редактор сохранил ресурс');assert.notEqual(final.active.version_id,active.active.version_id);
 console.log('PASS real editor forms, personal branches, separate PRs, independent sequential publication, stale candidate rejection and preservation of both changes');
 // A shared field produces a visible conflict and an explicit choice.
 const branch=final.active.version_id;
 const gA=structuredClone(final.active.graph),gB=structuredClone(final.active.graph);gA.resources[0].name='Конфликт A';gB.resources[0].name='Конфликт B';
 await api(e1,'/admin/drafts','POST',{id:'conflict-a',base_version_id:branch,graph:gA},201);await api(e2,'/admin/drafts','POST',{id:'conflict-b',base_version_id:branch,graph:gB},201);
 const cA=await api(e1,'/admin/pull-requests','POST',{draft_id:'conflict-a',expected_revision:1,title:'Конфликт A',description:'Первый вариант'},201),cB=await api(e2,'/admin/pull-requests','POST',{draft_id:'conflict-b',expected_revision:1,title:'Конфликт B',description:'Второй вариант'},201);
 await openPR(admin,cA.id);await prepare(admin);await accept(admin);await openPR(admin,cB.id);const choice=admin.getByRole('combobox',{name:/Решение: Ресурсы/});await choice.waitFor();await admin.screenshot({path:out+'/explicit-conflict.jpg'});await choice.selectOption('proposed');await click(admin,'Обновить основание PR');await notice(admin,'Основание обновлено');
 // Administrator uses existing forms to amend a proposal; prior gate is cleared.
 await click(admin,'Исправить предложение в редакторе');await notice(admin,'Открыта личная копия предложения');await admin.getByRole('heading',{name:'Политики',exact:true,level:1}).waitFor();const editDraft=new URLSearchParams((await admin.evaluate(()=>location.hash)).split('?')[1]).get('draft');
 await go(admin,'catalog/resources/'+root.id+'?draft='+editDraft);await admin.locator('[data-entity-form=resources]').waitFor();
 await admin.getByRole('textbox',{name:'Название',exact:true}).fill('Конфликт B исправлен администратором');await saveDraft(admin,editDraft);
 await click(admin,'Сохранить исправление в PR');await admin.getByRole('dialog').getByRole('button',{name:'Сохранить исправление',exact:true}).click();await notice(admin,'Предложение исправлено');
 assert.equal((await api(admin,'/admin/pull-requests/'+cB.id)).preview,null);await prepare(admin);
 await admin.getByRole('textbox',{name:'Комментарий к PR'}).fill('Рассмотрен только этот PR; другие изменения сохранены.');await click(admin,'Добавить комментарий');await notice(admin,'Комментарий сохранён');await admin.getByRole('heading',{name:'Обсуждение и история',exact:true}).waitFor();
 const downloadPromise=admin.waitForEvent('download');await click(admin,'Скачать комплект PR (JSON)');const download=await downloadPromise;await download.saveAs(out+'/exported-pr.json');const exported=JSON.parse(fs.readFileSync(out+'/exported-pr.json'));assert.equal(exported.pull_request.id,cB.id);assert.equal(exported.preview.passed,true);
 await admin.setViewportSize({width:390,height:844});assert.equal(await admin.evaluate(()=>document.documentElement.scrollWidth<=document.documentElement.clientWidth),true);await admin.screenshot({path:out+'/cabinet-mobile.jpg'});await admin.getByRole('textbox',{name:'Комментарий к PR'}).focus();await admin.keyboard.press('Tab');assert.notEqual(await admin.evaluate(()=>document.activeElement.tagName),'BODY');await accept(admin);
 final=await api(admin,'/admin/active/graph');assert.equal(final.active.graph.resources[0].name,'Конфликт B исправлен администратором');assert.equal(final.active.graph.people[0].name,'Первый редактор сохранил имя');
 await click(e1,'Выйти');await e1.getByRole('heading',{name:'Вход в кабинет',exact:true}).waitFor();assert.equal((await e1.request.get(base+'/admin/drafts')).status(),401);
 assert.deepEqual(errors,[]);console.log('PASS explicit conflict, admin correction through real editor, comment history, bound JSON export, keyboard/390px, publication and logout permissions');
}catch(e){await admin?.screenshot({path:out+'/failure.jpg',fullPage:true}).catch(()=>{});await e1?.screenshot({path:out+'/editor-failure.jpg',fullPage:true}).catch(()=>{});console.error(errors);throw e}finally{for(const c of contexts)await c.close();await browser.close()}
