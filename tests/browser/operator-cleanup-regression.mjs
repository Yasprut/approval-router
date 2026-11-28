import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import {chromium} from 'playwright';
if(process.env.SMOKE_ISOLATED!=='1')throw Error('Fresh isolated project required');
const base=process.env.UI_BASE_URL||'http://router:8081',browser=await chromium.launch({headless:true}),page=await browser.newPage({viewport:{width:1440,height:1000}}),errors=[],reads=[];
page.on('dialog',d=>d.accept());page.on('pageerror',e=>errors.push(e.message));page.on('request',r=>{if(r.method()==='GET'&&r.url().includes('/admin/'))reads.push(r.url());});
const api=async(path,method='GET',data)=>{const r=await page.request.fetch(base+path,{method,data});assert.ok(r.ok(),await r.text());return r.json();};
const button=name=>page.getByRole('button',{name,exact:true}),select=name=>page.getByRole('combobox',{name,exact:true});
try{
 const graph=JSON.parse(await fs.readFile('/src/examples/enterprise/catalog.json','utf8'));
 const draftID='cleanup-'+Date.now();
 const redis=graph.resources.find(r=>r.id==='redis-sessions');assert.equal(redis.category_id,'database');assert.equal(redis.attributes.dbms,'redis');
 await api('/admin/drafts','POST',{id:draftID,graph});await page.goto(base+'/#/rules/policies/db_read?draft='+draftID+'&context_category=database');
 await page.getByText('Контекст ресурса и совместные правила',{exact:true}).click();await page.getByText('Совместная схема и потенциальный охват',{exact:true}).click();
 await page.locator('.policy-context').getByText('Потенциальные правила для',{exact:false}).waitFor();
 const variants=select('Просмотреть вариант общей схемы');const options=await variants.locator('option').evaluateAll(xs=>xs.map(x=>x.value).filter(Boolean));assert(options.length>=2);
 await variants.selectOption(options[1]);assert.equal(await page.getByText('Не сохранено',{exact:true}).count(),0,'preview must not edit policy');
 assert.equal(await page.getByText('Если правило «',{exact:false}).count(),0,'no repeated hypothetical warning paragraphs');
 const saved=await api('/admin/drafts/'+draftID);assert.deepEqual(saved.graph.policies,graph.policies);
 await button('Добавить условие').click();await select('Условие 3').selectOption('resource_eq');
 const choices=await select('Ресурс').locator('option').evaluateAll(xs=>xs.map(x=>x.value).filter(Boolean));assert(choices.includes('redis-sessions'));assert(!choices.includes('checkout-service'));assert(choices.every(id=>graph.resources.find(r=>r.id===id)?.category_id==='database'));
 await select('Ресурс').selectOption('pg-orders-prod');await select('Категория').selectOption('service');assert.equal(await select('Ресурс').inputValue(),'pg-orders-prod','context change preserves incompatible selection');await page.locator('.condition-row .field-error').filter({hasText:'Ресурс не относится'}).waitFor();
 await select('Категория').selectOption('database');await page.locator('.condition-row').last().getByRole('button',{name:'Удалить условие',exact:true}).click();
 await button('Добавить условие').click();await select('Условие 3').selectOption('resource_attr_eq');await select('Атрибут').selectOption(JSON.stringify(['database','dbms','string']));await select('Значение').selectOption('redis');assert.match(await select('Значение').innerText(),/PostgreSQL/);
 await page.goto(base+'/#/catalog/categories/database?draft='+draftID);assert.equal(await select('Способ ввода').count(),3);await page.getByRole('button',{name:'Добавить название значения',exact:true}).last().click();await page.getByText('Технический код значения',{exact:true}).last().click();assert.match(await page.getByRole('textbox',{name:'Код значения',exact:true}).last().inputValue(),/^value-/);
 await page.goto(base+'/#/catalog/resources/redis-sessions?draft='+draftID);
 const dbms=page.locator('.subcard').filter({has:page.getByText('Задать: СУБД',{exact:true})});assert.equal(await dbms.getByRole('combobox',{name:'Значение',exact:true}).inputValue(),'redis');await dbms.getByRole('combobox',{name:'Значение',exact:true}).selectOption('postgresql');await dbms.getByRole('combobox',{name:'Значение',exact:true}).selectOption('redis');
 // UI edits above are discarded; validate unchanged fixture and all old routes.
 await api('/admin/prepare','POST',{version_id:draftID+'-version',draft_id:draftID,expected_revision:1});const preview=await api('/admin/previews','POST',{candidate_version_id:draftID+'-version'});assert.equal(preview.passed,true);assert.equal(preview.cases.length,22);
 const route=await api('/admin/versions/'+draftID+'-version/calculate','POST',{requester_id:'requester',resource_id:'redis-sessions',access_type_id:'db_read'});assert(route.result.Ready?.length>0&&!route.result.Reasons?.length,'Redis has a ready database route');
 const impact=await api('/admin/impacts','POST',{candidate_version_id:draftID+'-version',requester_id:'requester',max_scenarios:128,focus_resource_ids:['redis-sessions']});
 await page.goto(base+'/#/review?draft='+draftID+'&prepared='+draftID+'-version&preview='+preview.id+'&impact='+impact.id);await page.getByText('Анализ '+impact.id,{exact:false}).waitFor();await page.waitForLoadState('networkidle');
 assert(!reads.some(url=>url.endsWith('/admin/previews')),'closed history must not load');
 const before=reads.length;await page.getByText('Быстрые заявки на границах условий',{exact:true}).click();await button('Срок 29 дней').click();await page.waitForLoadState('networkidle');assert.equal(reads.length,before,'quick sample must not reload saved reports/snapshots/history');
 await button('Проверить актуальность отчёта').click();await page.waitForLoadState('networkidle');assert.equal(reads.length,before+1,'explicit refresh reads only report; immutable snapshots reused');
 await Promise.all([page.waitForResponse(r=>r.url()===base+'/admin/previews'),page.getByText('История и открытие сохранённого предпросмотра',{exact:true}).click()]);assert.equal(reads.length,before+2,'history loads on opening');
 assert.deepEqual(errors,[]);console.log('PASS view-only scheme, quiet warnings, dependent resource lists, preserved conflicts, attribute choices in resources/policies, 22 legacy routes, Redis route, zero reads on rerender, one live report refresh and lazy history');
}catch(error){console.error('UI errors:',errors);console.error('History:',await page.locator('.review-history').count()?await page.locator('.review-history').evaluate(e=>({open:e.open,text:e.innerText})):null);throw error;}finally{await browser.close();}
