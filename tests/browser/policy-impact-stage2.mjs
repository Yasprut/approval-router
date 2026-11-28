import assert from 'node:assert/strict';
import {chromium} from 'playwright';
if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Isolated project required');
const base=process.env.UI_BASE_URL||'http://router:8081';
const browser=await chromium.launch({headless:true}),page=await browser.newPage();
const api=async(path,method='GET',data)=>{const res=await page.request.fetch(base+path,{method,data});assert.ok(res.ok(),await res.text());return res.json()};
try{
 await page.goto(base);const graph=await api('/demo.json');
 graph.categories.push({id:'new-category',name:'Новая категория',access_types:[{id:'new-read',name:'Чтение нового'}],attributes:[{id:'criticality',name:'Критичность логическая',kind:'boolean'}]});
 graph.resources.push({id:'new-resource',name:'Новый ресурс',category_id:'new-category',requestable:true,attributes:{criticality:true}});
 graph.groups.push({id:'empty-group',name:'Пустая группа'});
 graph.assignments.push({id:'empty-bind',resource_id:'new-resource',role_id:'security',subject_kind:'group',subject_id:'empty-group'});
 graph.policies.push({id:'new-policy',name:'Новое общее правило',conditions:[{kind:'resource_attr_eq',attribute:'criticality',value:true},{kind:'duration_gt',value:30}],tasks:[{id:'new-task',position:'security',source:'target',role_id:'security',mode:'any_one'}]});
 const draft=await api('/admin/drafts','POST',{id:'scope-draft',graph});
 await page.goto(base+'/#/rules/policies/new-policy?draft=scope-draft');
 const attrs=page.getByRole('combobox',{name:'Атрибут',exact:true});await attrs.waitFor();
 const options=await attrs.locator('option').allTextContents();assert.ok(options.some(x=>x.includes('(string)')));assert.ok(options.some(x=>x.includes('(boolean)')));
 assert.match(await attrs.locator('option:checked').innerText(),/Новая категория/);
 assert.match(await page.locator('#content').innerText(),/разные типы/);
 await page.getByRole('button',{name:'Показать потенциальный охват',exact:true}).click();
 await page.locator('.policy-scope').getByText('Потенциально: 1 пар ресурс/доступ',{exact:false}).waitFor();
 assert.match(await page.locator('.policy-scope').innerText(),/Зависит от заявки: Срок больше 30 дней.*Новый ресурс.*Пустая назначенная группа/s);
 assert.equal((await api('/admin/drafts/scope-draft')).revision,draft.revision);assert.equal((await api('/admin/active')).active,null);
 await page.getByRole('spinbutton',{name:'Больше чем дней',exact:true}).fill('60');
 assert.match(await page.locator('.policy-scope').innerText(),/Область устарела/);
 await page.setViewportSize({width:390,height:844});await page.getByRole('button',{name:'Показать потенциальный охват',exact:true}).focus();await page.keyboard.press('Enter');
 await page.locator('.policy-scope').getByText('Потенциально: 1 пар ресурс/доступ',{exact:false}).waitFor();
 console.log('PASS typed definitions, Rego scope, dynamic field, empty group, no writes, stale, keyboard/mobile');
}finally{await browser.close()}
