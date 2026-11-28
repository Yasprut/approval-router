import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {chromium} from 'playwright';
if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Fresh isolated project required');
const base=process.env.UI_BASE_URL||'http://router:8081';
const browser=await chromium.launch({headless:true}),page=await browser.newPage({viewport:{width:1500,height:1000}}),errors=[];
page.on('pageerror',e=>errors.push(e.message));
const api=async(path,method='GET',data)=>{const response=await page.request.fetch(base+path,{method,data});assert.ok(response.ok(),`${path}: ${await response.text()}`);return response.json()};
const button=name=>page.getByRole('button',{name,exact:true}),select=name=>page.getByRole('combobox',{name,exact:true});
try{
 await page.goto(base);const graph=await api('/demo.json');
 await api('/admin/drafts','POST',{id:'operator-baseline',graph});await api('/admin/prepare','POST',{version_id:'operator-baseline',draft_id:'operator-baseline',expected_revision:1});const original=await api('/admin/previews','POST',{candidate_version_id:'operator-baseline'});assert.equal(original.passed,true);await api('/admin/publish','POST',{review_id:original.id,approved_result_sha256:original.result_sha256});
 await api('/admin/drafts','POST',{id:'operator-draft',graph});await page.goto(base+'/#/catalog/resources/pg143?draft=operator-draft');
 await button('Настроить правила этого ресурса').click();await page.locator('.entity-list').getByRole('button',{name:/^Технический владелец/}).waitFor();await page.getByText('Контекст ресурса и совместные правила',{exact:true}).click();
 await button('Создать правило для этого ресурса').click();assert.equal(await select('Ресурс').inputValue(),'pg143');
 await page.getByRole('textbox',{name:'Название',exact:true}).fill('Проверка 30–90 дней');
 await button('Добавить условие').click();await select('Условие 2').selectOption('duration_gte');await page.getByRole('spinbutton',{name:'Не меньше дней',exact:true}).fill('30');
 await button('Добавить условие').click();await select('Условие 3').selectOption('duration_lte');await page.getByRole('spinbutton',{name:'Не больше дней',exact:true}).fill('90');
 await button('Добавить условие').click();await select('Условие 4').selectOption('purpose_in');await button('Добавить значение').click();await page.getByRole('textbox',{name:'Значение 1',exact:true}).fill('audit');await button('Добавить значение').click();await page.getByRole('textbox',{name:'Значение 2',exact:true}).fill('support');
 await button('Добавить задачу').click();await select('Роль согласующих').selectOption('technical_owner');await select('Этап общей схемы').selectOption('technical');
 await page.getByText('Совместная схема и потенциальный охват',{exact:true}).click();await button('Показать потенциальный охват').click();await page.locator('.policy-scope').getByText('Потенциально: 1 пар ресурс/доступ',{exact:false}).waitFor();
 await button('Сохранить весь граф').click();await page.getByRole('alert').getByText('Сохранено:',{exact:false}).waitFor();
 const saved=await api('/admin/drafts/operator-draft');assert.equal(saved.graph.policy_semantics_version,2);const policy=saved.graph.policies.find(p=>p.name==='Проверка 30–90 дней');assert.deepEqual(policy.conditions[3].value,['audit','support']);
 assert.equal((await api('/admin/active')).active.version_id,'operator-baseline');
 await button('Подготовить снимок').click();await page.getByRole('heading',{name:'2. Произвольная проверочная заявка',exact:true}).waitFor();const prepared=new URL(page.url()).hash.match(/prepared=([^&]+)/)[1];
 for(const [days,purpose,matched] of [[29,'audit',false],[30,'audit',true],[90,'support',true],[91,'audit',false],[30,'other',false],[null,'audit',false]]){const req={requester_id:'requester',resource_id:'pg143',access_type_id:'modify',purpose,...(days===null?{}:{duration_days:days})};const calculated=await api('/admin/versions/'+prepared+'/calculate','POST',req);assert.equal(calculated.diagnostics.matched_policy_ids.includes(policy.id),matched,`${days}/${purpose}`)}
 await select('Ресурс').selectOption('pg143');await select('Виртуально отсутствует (без записи отпуска)').selectOption('anna');await button('Рассчитать').click();await page.getByRole('heading',{name:'Результат произвольной проверки',exact:true}).waitFor();assert.equal((await api('/admin/absences')).availability_revision,0);
 await button('Создать новый предпросмотр').click();await page.getByRole('heading',{name:'4. Сохранённый предпросмотр',exact:true}).waitFor();const previewID=new URL(page.url()).hash.match(/preview=([^&]+)/)[1];const bundle=await api('/admin/previews/'+previewID+'/bundle');assert.equal(createHash('sha256').update(Buffer.from(bundle.mandatory_result_bytes_base64,'base64')).digest('hex'),bundle.preview.result_sha256);
 const focus=await api('/admin/impacts','POST',{candidate_version_id:prepared,requester_id:'requester',max_scenarios:2048,focus_resource_ids:['pg143']});assert.equal(focus.complete,true);assert.deepEqual(focus.plan.pairs.map(p=>p.resource_id),['pg143']);const withImpact=await api('/admin/previews/'+previewID+'/bundle?impact_id='+focus.id);assert.equal(withImpact.impact.id,focus.id);
 await button('Я проверил результат · опубликовать именно этот предпросмотр').click();assert.match(await page.getByRole('dialog').innerText(),new RegExp(prepared));await page.getByRole('dialog').getByRole('button',{name:'Отмена',exact:true}).click();assert.equal((await api('/admin/active')).active.version_id,'operator-baseline');
 await api('/admin/drafts/operator-draft','PUT',{expected_revision:saved.revision,graph:saved.graph});await button('Проверить актуальность предпросмотра').click();await page.locator('.publication-summary').getByText('Черновик уже на ревизии',{exact:false}).waitFor();assert.equal(await button('Я проверил результат · опубликовать именно этот предпросмотр').isEnabled(),false);
 await page.setViewportSize({width:390,height:844});assert(await page.getByRole('link',{name:'Методичка оператора',exact:true}).isVisible());assert((await page.evaluate(()=>document.documentElement.scrollWidth))<=390,'narrow layout overflows');
 assert.deepEqual(errors,[]);console.log('PASS contextual creation, incomplete-task scope, version 2, inclusive boundaries, purpose list, frozen active, virtual absence, scoped impact, exact review digest, explicit confirmation, stale preview and narrow viewport');
}finally{await browser.close()}
