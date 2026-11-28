// Read the prepared live Atlas fixture and exercise operator calculations.
// No proposal, draft, assignment or active version is changed here.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {chromium} from 'playwright';
const base=process.env.UI_BASE_URL||'http://atlas-demo-router-1:8081';
const fixtures=process.env.FIXTURE_ROOT||'/fixtures',out=process.env.EVIDENCE_ROOT||'/evidence';
const credentials=JSON.parse(fs.readFileSync(fixtures+'/var/enterprise-testing/credentials.json'));
const manifest=JSON.parse(fs.readFileSync(out+'/manifest.json'));
const browser=await chromium.launch({headless:true}),contexts=[],errors=[];
let admin,editor;
const go=async(p,path)=>{await p.goto(base+'/#/'+path);await p.waitForLoadState('networkidle')};
const click=(p,name)=>p.getByRole('button',{name,exact:true}).click();
async function login(id){
 const context=await browser.newContext({viewport:{width:1440,height:1050}});contexts.push(context);
 const page=await context.newPage();page.on('pageerror',e=>errors.push(e.message));
 await page.goto(base);await page.getByRole('textbox',{name:'Логин',exact:true}).fill(id);
 await page.getByRole('textbox',{name:'Пароль',exact:true}).fill(credentials[id].password);
 await click(page,'Войти');await page.getByRole('heading',{name:'Конфигурации',exact:true}).waitFor();return page;
}
async function calculate(resource,days,purpose=''){
 await admin.getByRole('combobox',{name:'Получатель доступа',exact:true}).selectOption('requester');
 await admin.getByRole('combobox',{name:'Ресурс',exact:true}).selectOption(resource);
 await admin.getByRole('combobox',{name:'Вид доступа',exact:true}).selectOption('db_read');
 await admin.getByRole('textbox',{name:'Срок, дней (пусто — не указан)'}).fill(String(days));
 await admin.getByRole('textbox',{name:'Код цели (если указан)'}).fill(purpose);
 await click(admin,'Рассчитать');await admin.getByRole('heading',{name:'Рассчитанный маршрут',exact:true}).waitFor();
 return admin.locator('#test-feedback');
}
try{
 admin=await login('admin');editor=await login('editor1');
 await go(admin,'cabinet');
 for(const item of manifest.proposals)await admin.getByRole('button',{name:'Открыть PR: '+item.title,exact:true}).waitFor();
 await admin.screenshot({path:out+'/queue-nine-proposals.jpg',fullPage:true});
 const bad=manifest.proposals.find(p=>p.number===6);
 await go(admin,'cabinet?pr='+bad.id);await admin.getByRole('heading',{name:'Изменения этого предложения',exact:true}).waitFor();
 assert.equal(await admin.getByRole('button',{name:'Принять и опубликовать',exact:true}).isDisabled(),true);
 assert.match(await admin.locator('#content').innerText(),/Обязательные проверки не пройдены/);
 await admin.screenshot({path:out+'/missing-owner-blocks-publication.jpg',fullPage:true});
 const exception=manifest.proposals.find(p=>p.number===4);
 await go(admin,'cabinet?pr='+exception.id);await admin.getByRole('heading',{name:'Изменения этого предложения',exact:true}).waitFor();
 assert.ok(await admin.getByRole('checkbox',{name:'Подтверждаю рассмотрение общих требований и их охвата'}).count());
 await admin.screenshot({path:out+'/explicit-exception-review.jpg',fullPage:true});
 // Editor can read protected rules of their branch, but cannot edit them.
 await go(editor,'rules/policies/db_read?draft=enterprise-testing-01');
 await editor.locator('[data-entity-form=policies]').waitFor();
 assert.equal(await editor.getByRole('textbox',{name:'Название',exact:true}).isDisabled(),true);
 assert.ok(await editor.locator('.entity-panel.protected-common').count());
 await go(admin,'rules/layouts/demo-layout-demo-redis-empty?draft=enterprise-demo-v2');
 await admin.locator('[data-entity-form=layouts]').waitFor();
 assert.equal(await admin.locator('.position-card').count(),0);
 assert.equal(await admin.locator('.common-block').count(),2);
 await admin.screenshot({path:out+'/empty-redis-with-protected-blocks.jpg',fullPage:true});
 await go(admin,'review?prepared='+manifest.baseline.version_id);
 await admin.getByRole('heading',{name:'2. Произвольная проверочная заявка',exact:true}).waitFor();
 let feedback=await calculate('demo-redis-empty',31);
 assert.equal(await feedback.locator('.task.protected-common').count(),3);
 assert.equal(await feedback.locator('.task:not(.protected-common)').count(),0);
 await feedback.scrollIntoViewIfNeeded();await admin.screenshot({path:out+'/redis-empty-global-route.jpg'});
 feedback=await calculate('demo-pg-local',31);
 assert.equal(await feedback.locator('.task.protected-common').count(),3);
 assert.equal(await feedback.locator('.task:not(.protected-common)').count(),1);
 await feedback.scrollIntoViewIfNeeded();await admin.screenshot({path:out+'/postgres-local-between-common.jpg'});
 await admin.locator('.shared-scenarios summary').click();
 await admin.getByRole('button',{name:'Повторить общий сценарий: Redis: 30 дней, пустая локальная часть',exact:true}).waitFor();
 await click(admin,'Проверить общий набор на этом снимке');
 await admin.locator('.shared-batch-results').filter({hasText:'Проверка завершена: 9 из 9. Совпало 9.'}).waitFor({timeout:120000});
 assert.equal(await admin.locator('[data-batch-kind=matched]').count(),9);
 await admin.locator('.shared-batch-results').scrollIntoViewIfNeeded();
 await admin.screenshot({path:out+'/nine-shared-scenarios.jpg'});
 const session=await(await admin.request.get(base+'/admin/session')).json();
 const active=await(await admin.request.get(base+'/admin/active/graph')).json();
 assert.equal(active.active.version_id,manifest.baseline.version_id);
 const queue=await(await admin.request.get(base+'/admin/pull-requests')).json();
 assert.equal(queue.pull_requests.filter(p=>p.status==='open').length,9);
 assert.deepEqual(errors,[]);
 fs.writeFileSync(out+'/browser-results.json',JSON.stringify({passed:true,page_errors:errors,open_proposals:9,shared_scenarios:9,active_version_id:active.active.version_id,checks:['nine proposals visible','bad owner proposal blocked','exception acknowledgement visible','editor protected policy read-only','empty Redis layout retains common blocks','Redis and PostgreSQL real request forms','nine independent shared expectations match','active and all nine open PRs unchanged']},null,2)+'\n');
 console.log('PASS: real operator forms, nine open PRs, protected common routes, nine shared scenarios; no page errors');
}catch(e){await admin?.screenshot({path:out+'/browser-failure.jpg',fullPage:true}).catch(()=>{});throw e}
finally{for(const context of contexts)await context.close();await browser.close()}
