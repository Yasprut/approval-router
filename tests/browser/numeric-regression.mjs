import assert from 'node:assert/strict';
import {chromium} from 'playwright';

if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Use a separate Compose project with SMOKE_ISOLATED=1');
const base=process.env.UI_BASE_URL||'http://router:8081';
const browser=await chromium.launch({headless:true});
const page=await browser.newPage();
const errors=[];page.on('pageerror',error=>errors.push(error.message));
const id='numeric-'+Date.now();
const graph={format_version:1,policy_semantics_version:1,
  categories:[{id:'cat',name:'Числа',access_types:[{id:'read',name:'Чтение'}],attributes:[{id:'amount',name:'Сумма',kind:'integer'}]}],
  resources:[{id:'r',name:'Числовой ресурс',category_id:'cat',requestable:true,attributes:{amount:Number.MAX_SAFE_INTEGER}}],
  people:[{id:'a',name:'Анна'}],roles:[{id:'owner',name:'Владелец'}],assignments:[{id:'assignment',resource_id:'r',role_id:'owner',subject_kind:'person',subject_id:'a'}],
  layouts:[{id:'row',name:'Основной ряд',conditions:[],positions:[{id:'owner',kind:'parallel'}]}],
  policies:[{id:'p',name:'Числовое условие',conditions:[{kind:'category_eq',value:'cat'},{kind:'resource_attr_eq',attribute:'amount',value:Number.MAX_SAFE_INTEGER}],tasks:[{id:'task',position:'owner',source:'target',role_id:'owner',mode:'all'}]}]};
const api=async(path,method='GET',data)=>{const r=await page.request.fetch(base+path,{method,data});assert.ok(r.ok(),`${path}: ${r.status()} ${await r.text()}`);return r.json();};
let writes=0;page.on('request',r=>{if(r.method()==='PUT'&&r.url().endsWith('/admin/drafts/'+id))writes++;});
try {
  const active=(await api('/admin/active')).active?.version_id;
  await api('/admin/drafts','POST',{id,graph});
  await page.goto(base+`/#/catalog/resources/r?draft=${id}`);
  const value=()=>page.getByRole('spinbutton',{name:'Значение',exact:true});
  await value().waitFor();
  for(const input of ['9007199254740992','9007199254740990.9','-9007199254740992']) {
    const before=writes;await value().fill(input);await page.getByRole('button',{name:'Сохранить весь граф',exact:true}).click();
    await page.locator('#editor-validation').filter({hasText:'9 007 199 254 740 991'}).waitFor();
    assert.equal(writes,before,'unsafe number reached the server');
  }
  await value().fill('9007199254740991');await page.getByRole('button',{name:'Сохранить весь граф',exact:true}).click();
  await page.locator('#notice').filter({hasText:'Сохранено: ревизия 2'}).waitFor();
  assert.equal((await api('/admin/drafts/'+id)).graph.resources[0].attributes.amount,Number.MAX_SAFE_INTEGER);
  await page.goto(base+`/#/rules/policies/p?draft=${id}`);await value().waitFor();
  await value().fill('-9007199254740992');const before=writes;
  await page.getByRole('button',{name:'Сохранить весь граф',exact:true}).click();
  await page.locator('#editor-validation').filter({hasText:'9 007 199 254 740 991'}).waitFor();assert.equal(writes,before);
  await value().fill('-9007199254740991');await page.getByRole('button',{name:'Сохранить весь граф',exact:true}).click();
  await page.locator('#notice').filter({hasText:'Сохранено: ревизия 3'}).waitFor();
  assert.equal((await api('/admin/drafts/'+id)).graph.policies[0].conditions[1].value,-Number.MAX_SAFE_INTEGER);
  assert.equal((await api('/admin/active')).active?.version_id,active,'numeric draft changed the active version');
  assert.deepEqual(errors,[]);console.log('PASS exact integer boundaries, invalid fractional/large input blocked before save, policy conditions and unchanged active version');
}finally{await browser.close();}
